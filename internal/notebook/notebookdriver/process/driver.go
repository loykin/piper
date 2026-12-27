// Package process starts notebook servers as processes of this host.
package process

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/loykin/piper/internal/hostserver"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/process"
)

// Driver implements notebookdriver.Driver on engine.
type Driver struct{ engine *hostprocess.Engine }

var _ notebookdriver.Driver = (*Driver)(nil)

func New(engine *hostprocess.Engine) *Driver { return &Driver{engine: engine} }

// ValidateSpec accepts a notebook placed on baremetal: a host process needs
// nothing from the manifest's driver blocks.
func (r *Driver) ValidateSpec(spec notebook.Notebook) error {
	return manifest.ValidateRuntimePlacement(spec.Spec.Driver.Placement, manifest.RuntimeBaremetal)
}

// Env reads driver.process.env:
//
//   - empty: the venv {workDir}/.venv
//   - conda:name: an existing conda env, used as it is
//   - a path: that venv
func (r *Driver) Env(spec notebook.Notebook, workDir string) string {
	if p := spec.Spec.Driver.Process; p != nil && p.Env != "" {
		return p.Env
	}
	return filepath.Join(workDir, ".venv")
}

// Run implements notebookdriver.Driver.
func (r *Driver) Run(ctx context.Context, s hostserver.Server, req notebookdriver.RunRequest, onExit func(hostserver.Exit)) error {
	envPath := r.Env(req.Spec, req.WorkDir)
	command, err := launchCommand(req, envPath, s.Port)
	if err != nil {
		return err
	}
	env := make(map[string]string, len(req.ExtraEnv)+3)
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
		env["JUPYTER_DATA_DIR"] = jupyterDataDir
		env["JUPYTER_CONFIG_DIR"] = filepath.Join(envPath, "jupyter-config")
		env["JUPYTER_RUNTIME_DIR"] = filepath.Join(envPath, "jupyter-runtime")
	}
	for _, kv := range req.ExtraEnv {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			env[k] = v
		}
	}

	spec := process.ProcessSpec{Command: command, Dir: req.WorkDir, Env: env}
	if p := req.Spec.Spec.Driver.Process; p != nil {
		spec.GPUs = p.GPUs
	}
	return r.engine.Run(ctx, s, spec, onExit)
}

// launchCommand builds the shell command that is the whole start: it fills the
// Python environment, runs the prepare steps and becomes JupyterLab. Jupyter
// gets the per-start token like the docker and k8s drivers: Piper's proxy
// injects it, so a direct request to the local port without the token is
// rejected. env is Driver.Env.
func launchCommand(req notebookdriver.RunRequest, env string, port int) ([]string, error) {
	prepSteps := req.Spec.Spec.Prepare.RunSteps()
	jupyterArgs := notebook.JupyterLabArgs(req.BaseURL, req.Token, req.WorkDir, port)
	if condaName, ok := strings.CutPrefix(env, "conda:"); ok {
		if condaName == "" {
			return nil, fmt.Errorf("conda env name is empty in %q", env)
		}
		script, err := notebook.BuildLaunchScript(nil, prepSteps, append([]string{"jupyter", "lab"}, jupyterArgs...), req.WorkDir)
		if err != nil {
			return nil, err
		}
		return []string{"conda", "run", "--no-capture-output", "-n", condaName, "sh", "-lc", script}, nil
	}
	jupyter := filepath.Join(env, "bin", "jupyter-lab")
	script, err := notebook.BuildLaunchScript(venvSetup(env), prepSteps, append([]string{jupyter}, jupyterArgs...), req.WorkDir)
	if err != nil {
		return nil, err
	}
	return []string{"sh", "-lc", script}, nil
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
