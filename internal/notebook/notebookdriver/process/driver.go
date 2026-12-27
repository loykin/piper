package process

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/processlog"
	"github.com/loykin/piper/internal/workloadlog"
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
	pidDir     string // PID, meta and log files
}

func New(notebooksRoot string) *Driver {
	if notebooksRoot == "" {
		notebooksRoot = "notebooks"
	}
	absRoot, _ := filepath.Abs(notebooksRoot)
	return &Driver{
		supervisor: process.NewProcessSupervisor(),
		pidDir:     filepath.Join(absRoot, ".piper", "processes"),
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

func (r *Driver) logFile(name string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(r.pidDir, fmt.Sprintf("%x.log", sum[:16]))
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

func (r *Driver) Start(_ context.Context, req notebookdriver.StartRequest) (*notebookdriver.StartedHandle, error) {
	var env, gpus string
	if req.Spec.Spec.Driver.Process != nil {
		env = req.Spec.Spec.Driver.Process.Env
		gpus = req.Spec.Spec.Driver.Process.GPUs
	}

	logFile := r.logFile(req.RuntimeName)
	if err := processlog.Reset(logFile); err != nil {
		return nil, fmt.Errorf("empty log file for %q: %w", req.RuntimeName, err)
	}

	command, envPath, err := launchCommand(req, env)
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
		return nil, fmt.Errorf("write process meta for %q: %w", req.RuntimeName, err)
	}

	extraEnvMap := make(map[string]string, len(req.ExtraEnv)+3)
	if !strings.HasPrefix(envPath, "conda:") {
		// Isolate Jupyter's kernelspec search to this notebook's own venv.
		// Without this, jupyter-lab (launched via a login shell below, so
		// $HOME resolves to the real OS user's home) also searches the host
		// user's global kernel directory (e.g. ~/Library/Jupyter/kernels on
		// macOS) and any kernel found there — including ones belonging to
		// entirely unrelated projects on the same host — can shadow the
		// venv-local "python3" kernel venvSetup installs, since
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
	stopLimit := processlog.KeepUnderLimit(logFile)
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
		stopLimit()
		if req.OnExit != nil {
			last := ""
			if status == notebook.StatusFailed {
				last = workloadlog.Last(func(emit func(workloadlog.Line) error) error {
					return processlog.Read(context.Background(), logFile, "", nil, emit)
				})
			}
			req.OnExit(status, last)
		}
	})
	if err != nil {
		_ = os.Remove(metaPath)
		stopLimit()
		return nil, err
	}

	return &notebookdriver.StartedHandle{Endpoint: endpoint, PID: pid, Token: req.Token, EnvPath: envPath}, nil
}

// launchCommand builds the shell command that is the whole start: it fills the
// Python environment, runs the prepare steps and becomes JupyterLab. Jupyter
// gets the per-start token like the docker and k8s drivers: Piper's proxy
// injects it, so a direct request to the local port without the token is
// rejected. specEnv is driver.process.env:
//
//   - empty: the venv {workDir}/.venv
//   - conda:name: an existing conda env, used as it is
//   - a path: that venv
func launchCommand(req notebookdriver.StartRequest, specEnv string) (command []string, envPath string, err error) {
	prepSteps := req.Spec.Spec.Prepare.RunSteps()
	jupyterArgs := notebook.JupyterLabArgs(req.BaseURL, req.Token, req.WorkDir, req.Port)
	if condaName, ok := strings.CutPrefix(specEnv, "conda:"); ok {
		if condaName == "" {
			return nil, "", fmt.Errorf("conda env name is empty in %q", specEnv)
		}
		script, err := notebook.BuildLaunchScript(nil, prepSteps, append([]string{"jupyter", "lab"}, jupyterArgs...), req.WorkDir)
		if err != nil {
			return nil, "", err
		}
		return []string{"conda", "run", "--no-capture-output", "-n", condaName, "sh", "-lc", script}, specEnv, nil
	}
	venv := specEnv
	if venv == "" {
		venv = filepath.Join(req.WorkDir, ".venv")
	}
	jupyter := filepath.Join(venv, "bin", "jupyter-lab")
	script, err := notebook.BuildLaunchScript(venvSetup(venv), prepSteps, append([]string{jupyter}, jupyterArgs...), req.WorkDir)
	if err != nil {
		return nil, "", err
	}
	return []string{"sh", "-lc", script}, venv, nil
}

// venvSetup returns the script lines that create venv and install JupyterLab
// where they are missing. Each line looks at what is there, so a setup that was
// stopped halfway is completed by the next start.
func venvSetup(venv string) []string {
	// The login shell that runs the script may have another PATH than Piper.
	python3, err := exec.LookPath("python3")
	if err != nil {
		python3 = "python3" // the shell says that it is missing, if it is needed
	}
	python := notebook.ShellQuote(filepath.Join(venv, "bin", "python"))
	jupyter := notebook.ShellQuote(filepath.Join(venv, "bin", "jupyter-lab"))
	return []string{
		"if ! [ -x " + jupyter + " ] || ! " + python + " -c 'import ipykernel'; then",
		"echo 'Installing JupyterLab'",
		"[ -x " + python + " ] || " + notebook.ShellQuote(python3) + " -m venv " + notebook.ShellQuote(venv),
		python + " -m pip --version || " + python + " -m ensurepip --upgrade --default-pip",
		python + " -m pip install --disable-pip-version-check jupyterlab ipykernel",
		python + " -m ipykernel install --sys-prefix --name python3 --display-name 'Python 3'",
		"fi",
	}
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
		stopLimit := processlog.KeepUnderLimit(r.logFile(meta.RuntimeName))
		_, running, recoverErr := r.supervisor.Recover(process.ProcessSpec{
			Name:    meta.RuntimeName,
			Port:    meta.Port,
			PIDFile: r.pidFile(meta.RuntimeName),
		}, func(status string) {
			_ = os.Remove(metaPath)
			stopLimit()
			<-onExitReady
			if onExit != nil {
				onExit(status)
			}
		})
		if recoverErr != nil || !running {
			_ = os.Remove(metaPath)
			stopLimit()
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

// Logs reads the server's log file.
func (r *Driver) Logs(ctx context.Context, name, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	var running func() bool
	if follow {
		running = r.supervisor.Running(name)
	}
	return processlog.Read(ctx, r.logFile(name), cursor, running, emit)
}

// RemoveLog deletes the server's log file.
func (r *Driver) RemoveLog(name string) error { return processlog.Remove(r.logFile(name)) }
