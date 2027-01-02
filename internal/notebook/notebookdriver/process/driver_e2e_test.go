//go:build !windows

package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
)

const e2eName = "process-crash-recover"

func e2eServer(port int) hostserver.Server {
	return hostserver.Server{ProjectID: "e2e", Name: e2eName, Port: port, ReadyPath: "/notebooks/" + e2eName + "/proxy/api"}
}

func runE2E(t *testing.T, e *hostprocess.Engine, s hostserver.Server, envRoot, workDir string) <-chan hostserver.Exit {
	t.Helper()
	var spec notebook.Notebook
	spec.Spec.Driver.Process = &manifest.NotebookProcessSpec{Env: envRoot}
	exited := make(chan hostserver.Exit, 1)
	if err := New(e).Run(t.Context(), s, notebookdriver.RunRequest{
		Spec: spec, WorkDir: workDir, BaseURL: strings.TrimSuffix(s.ReadyPath, "api"),
	}, func(e hostserver.Exit) { exited <- e }); err != nil {
		t.Fatalf("run process notebook: %v", err)
	}
	return exited
}

// Piper crashes, finds the notebook again and stops it; the notebook starts again,
// crashes, and starts and stops once more.
func TestProcessRuntimeE2E_WorkerCrashRecoverRestart(t *testing.T) {
	envRoot := requireProcessNotebookE2E(t)
	dir, workDir := t.TempDir(), t.TempDir()
	s := e2eServer(enginetest.FreePort(t))

	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProcessRuntimeE2E_CrashHelper$")
	helper.Env = append(os.Environ(),
		"PIPER_PROCESS_E2E_CRASH_PORT="+strconv.Itoa(s.Port),
		"PIPER_PROCESS_E2E_ENV_ROOT="+envRoot,
		"PIPER_PROCESS_E2E_DIR="+dir,
		"PIPER_PROCESS_E2E_WORK_DIR="+workDir,
	)
	if output, err := helper.CombinedOutput(); err != nil {
		t.Fatalf("crash helper: %v\n%s", err, output)
	}

	e := hostprocess.New(dir)
	t.Cleanup(func() { _ = e.Stop(context.Background(), s.ProjectID, s.Name) })
	stop := func(exited <-chan hostserver.Exit) {
		t.Helper()
		if err := e.Stop(t.Context(), s.ProjectID, s.Name); err != nil {
			t.Fatalf("stop process notebook: %v", err)
		}
		enginetest.WaitExit(t, exited)
	}
	found, exits := enginetest.Recover(t, e)
	if len(found) != 1 || found[0] != s {
		t.Fatalf("recovered = %+v, want %+v", found, s)
	}
	enginetest.WaitReady(t, e, s)
	stop(exits[e2eName])

	s = e2eServer(enginetest.FreePort(t))
	exited := runE2E(t, e, s, envRoot, workDir)
	enginetest.WaitReady(t, e, s)
	pidFile, err := os.ReadFile(filepath.Join(dir, s.ID()+".pid"))
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(pidFile), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		t.Fatalf("crash process notebook: %v", err)
	}
	if exit := enginetest.WaitExit(t, exited); !exit.Failed {
		t.Fatalf("exit = %+v, want failed", exit)
	}

	s = e2eServer(enginetest.FreePort(t))
	exited = runE2E(t, e, s, envRoot, workDir)
	enginetest.WaitReady(t, e, s)
	stop(exited)
}

// TestProcessRuntimeE2E_CrashHelper starts a notebook and exits without cleanup, as a
// Piper that crashes while the notebook keeps running.
func TestProcessRuntimeE2E_CrashHelper(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("PIPER_PROCESS_E2E_CRASH_PORT"))
	if err != nil {
		t.Skip("crash helper is only run as a subprocess")
	}
	runE2E(t, hostprocess.New(os.Getenv("PIPER_PROCESS_E2E_DIR")), e2eServer(port),
		os.Getenv("PIPER_PROCESS_E2E_ENV_ROOT"), os.Getenv("PIPER_PROCESS_E2E_WORK_DIR"))
	os.Exit(0)
}

func requireProcessNotebookE2E(t *testing.T) string {
	t.Helper()
	if os.Getenv("PIPER_NOTEBOOK_PROCESS_E2E") != "1" {
		t.Skip("set PIPER_NOTEBOOK_PROCESS_E2E=1 to run process notebook e2e")
	}
	envRoot := os.Getenv("PIPER_NOTEBOOK_PROCESS_E2E_ENV")
	if envRoot == "" {
		jupyterPath, err := exec.LookPath("jupyter-lab")
		if err != nil {
			t.Skipf("jupyter-lab is not installed: %v", err)
		}
		envRoot = filepath.Dir(filepath.Dir(jupyterPath))
	}

	jupyterPath := filepath.Join(envRoot, "bin", "jupyter-lab")
	pythonPath := filepath.Join(envRoot, "bin", "python")
	if _, err := os.Stat(jupyterPath); err != nil {
		t.Skipf("jupyter-lab is not installed in %q: %v", envRoot, err)
	}
	if _, err := os.Stat(pythonPath); err != nil {
		t.Skipf("python is not installed in %q: %v", envRoot, err)
	}
	if err := exec.Command(pythonPath, "-c", "import ipykernel").Run(); err != nil {
		t.Skipf("ipykernel is not installed in %q", envRoot)
	}
	if err := exec.Command(jupyterPath, "--version").Run(); err != nil {
		t.Skipf("jupyter-lab in %q is not executable: %v", envRoot, err)
	}
	return envRoot
}
