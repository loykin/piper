package process

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/processlog"
)

// processMeta stores the workload identity alongside the PID file so that a
// restarting server can map from a PID file back to its project and notebook name.
type processMeta struct {
	ProjectID   string `json:"project_id"`
	Name        string `json:"name"`
	RuntimeName string `json:"runtime_name"`
	Port        int    `json:"port"`
}

type Driver struct {
	supervisor *process.ProcessSupervisor
	pidDir     string
	mu         sync.Mutex
	collectors map[string]func() // runtime name -> stop function of its log follower
}

func New(notebooksRoot string) *Driver {
	if notebooksRoot == "" {
		notebooksRoot = "notebooks"
	}
	absRoot, _ := filepath.Abs(notebooksRoot)
	return &Driver{
		supervisor: process.NewProcessSupervisor(),
		pidDir:     filepath.Join(absRoot, ".piper", "processes"),
		collectors: make(map[string]func()),
	}
}

func (r *Driver) pidFile(name string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(r.pidDir, fmt.Sprintf("%x.pid", sum[:16]))
}

func (r *Driver) metaFile(name string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(r.pidDir, fmt.Sprintf("%x.meta.json", sum[:16]))
}

func (r *Driver) writeMeta(name string, meta processMeta) error {
	if err := os.MkdirAll(r.pidDir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(r.metaFile(name), data, 0o644)
}

// ValidateSpec accepts a notebook placed on baremetal: a host process needs
// nothing from the manifest's driver blocks.
func (r *Driver) ValidateSpec(spec notebook.Notebook) error {
	return manifest.ValidateRuntimePlacement(spec.Spec.Driver.Placement, manifest.RuntimeBaremetal)
}

func (r *Driver) Start(ctx context.Context, req notebookdriver.StartRequest) (*notebookdriver.StartedHandle, error) {
	var env, gpus string
	if req.Spec.Spec.Driver.Process != nil {
		env = req.Spec.Spec.Driver.Process.Env
		gpus = req.Spec.Spec.Driver.Process.GPUs
	}

	prepSteps := req.Spec.Spec.Prepare.RunSteps()
	bin, extraArgs, envPath, err := prepareProcessEnv(ctx, env, req.WorkDir, true)
	if err != nil {
		return nil, err
	}

	command, err := launchCommand(req, bin, extraArgs, envPath, prepSteps)
	if err != nil {
		return nil, err
	}

	// Write meta file for crash recovery before starting the process.
	meta := processMeta{
		ProjectID:   req.ProjectID,
		Name:        req.Name,
		RuntimeName: req.RuntimeName,
		Port:        req.Port,
	}
	if err := r.writeMeta(req.RuntimeName, meta); err != nil {
		if req.LogSink != nil {
			req.LogSink.Stop()
		}
		return nil, fmt.Errorf("write process meta for %q: %w", req.RuntimeName, err)
	}

	var logFile string
	if req.LogSink != nil {
		logFile = filepath.Join(req.WorkDir, ".piper", "logs", req.RuntimeName+".log")
		if mkErr := os.MkdirAll(filepath.Dir(logFile), 0o755); mkErr != nil {
			_ = os.Remove(r.metaFile(req.RuntimeName))
			req.LogSink.Stop()
			return nil, fmt.Errorf("create log dir for %q: %w", req.RuntimeName, mkErr)
		}
		// Truncate before starting the collector. supervisor.Start also truncates
		// via '>', but there is a window between collector start and process start
		// where freader could read stale bytes from a previous run.
		f, mkErr := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if mkErr != nil {
			_ = os.Remove(r.metaFile(req.RuntimeName))
			req.LogSink.Stop()
			return nil, fmt.Errorf("truncate log file for %q: %w", req.RuntimeName, mkErr)
		}
		_ = f.Close()
		// Register the collector before starting the process to eliminate the
		// race where a fast-exiting process fires OnExit before we store the
		// stop function — which would leak the collector goroutine.
		stop := processlog.FollowToSink(logFile, logsink.NotebookRunID(req.Name), logsink.RuntimeStep, req.LogSink)
		r.mu.Lock()
		r.collectors[req.RuntimeName] = stop
		r.mu.Unlock()
	}

	extraEnvMap := make(map[string]string, len(req.ExtraEnv)+3)
	if !strings.HasPrefix(envPath, "conda:") {
		// Isolate Jupyter's kernelspec search to this notebook's own venv.
		// Without this, jupyter-lab (launched via a login shell below, so
		// $HOME resolves to the real OS user's home) also searches the host
		// user's global kernel directory (e.g. ~/Library/Jupyter/kernels on
		// macOS) and any kernel found there — including ones belonging to
		// entirely unrelated projects on the same host — can shadow the
		// venv-local "python3" kernel ensureVenv just installed, since
		// Jupyter's search order gives the user directory priority over
		// sys.prefix. Mirrors internal/pipeline/executor.ExecConfig.Env's
		// JUPYTER_DATA_DIR isolation for the batch/papermill path.
		jupyterDataDir := filepath.Join(envPath, "share", "jupyter")
		extraEnvMap["JUPYTER_DATA_DIR"] = jupyterDataDir
		extraEnvMap["JUPYTER_CONFIG_DIR"] = filepath.Join(envPath, "jupyter-config")
		extraEnvMap["JUPYTER_RUNTIME_DIR"] = filepath.Join(envPath, "jupyter-runtime")
	}
	for _, kv := range req.ExtraEnv {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			extraEnvMap[kv[:idx]] = kv[idx+1:]
		}
	}

	metaPath := r.metaFile(req.RuntimeName)
	pid, endpoint, err := r.supervisor.Start(process.ProcessSpec{
		Name:    req.RuntimeName,
		Command: command,
		Dir:     req.WorkDir,
		Port:    req.Port,
		GPUs:    gpus,
		Env:     extraEnvMap,
		PIDFile: r.pidFile(req.RuntimeName),
		LogFile: logFile,
	}, func(status string) {
		_ = os.Remove(metaPath)
		r.mu.Lock()
		stop := r.collectors[req.RuntimeName]
		delete(r.collectors, req.RuntimeName)
		r.mu.Unlock()
		if stop != nil {
			stop()
		}
		if req.LogSink != nil {
			req.LogSink.Stop()
		}
		if req.OnExit != nil {
			req.OnExit(status)
		}
	})
	if err != nil {
		// Process failed to start: clean up the pre-registered collector, sink, and meta file.
		_ = os.Remove(metaPath)
		r.mu.Lock()
		stop := r.collectors[req.RuntimeName]
		delete(r.collectors, req.RuntimeName)
		r.mu.Unlock()
		if stop != nil {
			stop()
		}
		if req.LogSink != nil {
			req.LogSink.Stop()
		}
		return nil, err
	}

	return &notebookdriver.StartedHandle{Endpoint: endpoint, PID: pid, Token: req.Token, EnvPath: envPath}, nil
}

// launchCommand builds the shell command that runs prepare steps and then
// JupyterLab. Jupyter gets the per-start token like the docker and k8s
// drivers: Piper's proxy injects it, so a direct request to the local port
// without the token is rejected.
func launchCommand(req notebookdriver.StartRequest, bin string, extraArgs []string, envPath string, prepSteps []notebook.NotebookPrepareStep) ([]string, error) {
	jupyterArgs := notebook.JupyterLabArgs(req.BaseURL, req.Token, req.WorkDir, req.Port)
	if condaName, ok := strings.CutPrefix(envPath, "conda:"); ok {
		if condaName == "" {
			return nil, fmt.Errorf("conda env name is empty in %q", envPath)
		}
		script, err := notebook.BuildLaunchScript(nil, prepSteps, append([]string{"jupyter", "lab"}, jupyterArgs...), req.WorkDir)
		if err != nil {
			return nil, err
		}
		return []string{bin, "run", "--no-capture-output", "-n", condaName, "sh", "-lc", script}, nil
	}
	baseCommand := append(append([]string{bin}, extraArgs...), jupyterArgs...)
	script, err := notebook.BuildLaunchScript(nil, prepSteps, baseCommand, req.WorkDir)
	if err != nil {
		return nil, err
	}
	return []string{"sh", "-lc", script}, nil
}

// Recover scans the PID metadata directory for notebooks left from a previous
// server instance. For each found workload the process liveness is validated
// using its PID file; living processes are re-attached, dead ones are reported
// as terminal so the record gets an up-to-date stopped status.
func (r *Driver) Recover(_ context.Context, onRecovered func(notebookdriver.RecoveredHandle) func(string), onTerminal func(notebookdriver.RecoveredHandle, string)) error {
	entries, err := os.ReadDir(r.pidDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		metaPath := filepath.Join(r.pidDir, entry.Name())
		data, readErr := os.ReadFile(metaPath)
		if readErr != nil {
			_ = os.Remove(metaPath)
			continue
		}
		var meta processMeta
		if unmarshalErr := json.Unmarshal(data, &meta); unmarshalErr != nil {
			_ = os.Remove(metaPath)
			continue
		}
		rec := notebookdriver.RecoveredHandle{
			ProjectID:   meta.ProjectID,
			Name:        meta.Name,
			RuntimeName: meta.RuntimeName,
			Port:        meta.Port,
		}
		var onExit func(string)
		onExitReady := make(chan struct{})
		_, running, recoverErr := r.supervisor.Recover(process.ProcessSpec{
			Name:    meta.RuntimeName,
			Port:    meta.Port,
			PIDFile: r.pidFile(meta.RuntimeName),
		}, func(status string) {
			_ = os.Remove(metaPath)
			<-onExitReady
			if onExit != nil {
				onExit(status)
			}
		})
		if recoverErr != nil || !running {
			_ = os.Remove(metaPath)
			close(onExitReady)
			onTerminal(rec, notebook.StatusStopped)
			continue
		}
		onExit = onRecovered(rec)
		close(onExitReady)
	}
	return nil
}

func (r *Driver) Stop(_ context.Context, name string) error {
	return r.supervisor.Stop(name)
}

// prepareProcessEnv resolves or auto-creates the Python environment for a notebook.
//
//   - empty        -> auto-create venv at {workDir}/.venv, install jupyterlab/ipykernel if needed
//   - conda:name   -> use existing conda env
//   - /path/to/venv -> use existing venv, installing missing jupyterlab/ipykernel if needed
func prepareProcessEnv(ctx context.Context, specEnv, workDir string, bootstrap bool) (bin string, extraArgs []string, envPath string, err error) {
	if strings.HasPrefix(specEnv, "conda:") {
		condaName := strings.TrimPrefix(specEnv, "conda:")
		if condaName == "" {
			return "", nil, "", fmt.Errorf("conda env name is empty in %q", specEnv)
		}
		conda, err := exec.LookPath("conda")
		if err != nil {
			return "", nil, "", fmt.Errorf("conda not found in PATH")
		}
		return conda, []string{"run", "--no-capture-output", "-n", condaName, "jupyter", "lab"}, "conda:" + condaName, nil
	}

	venvPath := specEnv
	if venvPath == "" {
		venvPath = filepath.Join(workDir, ".venv")
	}

	if err := ensureVenv(ctx, venvPath, bootstrap); err != nil {
		return "", nil, "", err
	}

	for _, candidate := range []string{
		filepath.Join(venvPath, "bin", "jupyter-lab"),
		filepath.Join(venvPath, "bin", "jupyter"),
	} {
		info, statErr := os.Stat(candidate)
		if statErr != nil || info.IsDir() {
			continue
		}
		if filepath.Base(candidate) == "jupyter" {
			return candidate, []string{"lab"}, venvPath, nil
		}
		return candidate, nil, venvPath, nil
	}
	return "", nil, "", fmt.Errorf("jupyter not found in venv %q after setup", venvPath)
}

// ensureVenv creates and fills venvPath. ctx ends the installs, which can run
// again, but not the few seconds of creating the venv: half of one would pass
// for a whole one the next time.
func ensureVenv(ctx context.Context, venvPath string, bootstrap bool) error {
	python := filepath.Join(venvPath, "bin", "python")
	if _, err := os.Stat(python); err != nil {
		slog.Info("creating venv", "path", venvPath)
		out, err := exec.Command("python3", "-m", "venv", venvPath).CombinedOutput()
		if err != nil {
			return fmt.Errorf("create venv %q: %w: %s", venvPath, err, strings.TrimSpace(string(out)))
		}
	}
	if !bootstrap {
		return nil
	}
	if hasVenvCommand(venvPath, "jupyter-lab") && hasPythonModule(python, "ipykernel") {
		return nil
	}
	slog.Info("installing notebook process dependencies", "venv", venvPath)
	pip := filepath.Join(venvPath, "bin", "pip")
	out, err := exec.CommandContext(ctx, pip, "install", "--quiet", "jupyterlab", "ipykernel").CombinedOutput()
	if err != nil {
		return fmt.Errorf("install notebook dependencies in %q: %w: %s", venvPath, err, strings.TrimSpace(string(out)))
	}
	out, err = exec.CommandContext(ctx, python, "-m", "ipykernel", "install", "--sys-prefix", "--name", "python3", "--display-name", "Python 3").CombinedOutput()
	if err != nil {
		return fmt.Errorf("install ipykernel spec in %q: %w: %s", venvPath, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func hasVenvCommand(venvPath, name string) bool {
	path := filepath.Join(venvPath, "bin", name)
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func hasPythonModule(python, module string) bool {
	return exec.Command(python, "-c", "import "+module).Run() == nil
}
