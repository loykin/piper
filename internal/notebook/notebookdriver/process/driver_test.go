package process

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/notebook/notebookdriver/drivertest"
	"github.com/loykin/piper/internal/workloadlog"
)

var _ notebookdriver.Driver = (*Driver)(nil)
var _ notebookdriver.Recoverable = (*Driver)(nil)

func TestProcessDriverContract(t *testing.T) {
	root := t.TempDir()
	drivertest.RunContract(t, func() notebookdriver.Driver { return New(root) })
}

func TestProcessRecoverableContract(t *testing.T) {
	root := t.TempDir()
	drivertest.RunRecoverableContract(t, func() interface {
		notebookdriver.Driver
		notebookdriver.Recoverable
	} {
		return New(root)
	})
}

// The baremetal Jupyter listens on a host port, so it must require the
// per-start token like the docker and k8s drivers; Piper's proxy injects it.
func TestProcessLaunchCommandRequiresToken(t *testing.T) {
	req := notebookdriver.StartRequest{
		BaseURL: "/notebooks/demo/proxy/",
		WorkDir: "/work/demo",
		Port:    18888,
		Token:   "tok-123",
	}
	for _, tc := range []struct {
		name, bin, envPath string
		extraArgs          []string
	}{
		{name: "venv", bin: "/venv/bin/jupyter-lab", envPath: "/venv"},
		{name: "conda", bin: "/usr/bin/conda", envPath: "conda:ml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := launchCommand(req, tc.bin, tc.extraArgs, tc.envPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			script := cmd[len(cmd)-1]
			for _, want := range []string{"--ServerApp.token=tok-123", "--IdentityProvider.token=tok-123"} {
				if !strings.Contains(script, want) {
					t.Fatalf("script = %q, want %q", script, want)
				}
			}
		})
	}
}

// A host process needs nothing from the driver blocks; only placement.runtime
// is checked.
func TestValidateSpecChecksPlacementOnly(t *testing.T) {
	d := New(t.TempDir())
	var spec notebook.Notebook
	for _, runtime := range []string{"", "baremetal"} {
		spec.Spec.Driver.Placement.Runtime = runtime
		if err := d.ValidateSpec(spec); err != nil {
			t.Fatalf("placement %q: %v", runtime, err)
		}
	}
	spec.Spec.Driver.Placement.Runtime = "docker"
	if err := d.ValidateSpec(spec); err == nil || !strings.Contains(err.Error(), "placement.runtime") {
		t.Fatalf("docker placement: err = %v, want rejection", err)
	}
}

// Each start has a fresh log, which stays after the server's end until the
// notebook is deleted.
func TestLogOfANotebook(t *testing.T) {
	d, venv := New(t.TempDir()), t.TempDir()
	if err := os.Mkdir(filepath.Join(venv, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"python": "exit 0", "jupyter-lab": "echo started by $RUN; exit 3"} {
		if err := os.WriteFile(filepath.Join(venv, "bin", name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var spec notebook.Notebook
	spec.Spec.Driver.Process = &manifest.DriverProcessSpec{Env: venv}
	for _, run := range []string{"one", "two"} {
		exited := make(chan string, 1)
		if _, err := d.Start(t.Context(), notebookdriver.StartRequest{
			RuntimeName: "p__nb", Name: "nb", Spec: spec, WorkDir: t.TempDir(), Port: 18888, Token: "tok",
			ExtraEnv: []string{"RUN=" + run}, OnExit: func(status string) { exited <- status },
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-exited:
		case <-time.After(15 * time.Second):
			t.Fatal("the server did not exit")
		}
		var got []string
		if err := d.Logs(t.Context(), "p__nb", "", true, func(l workloadlog.Line) error {
			got = append(got, l.Text)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []string{"started by " + run}) {
			t.Fatalf("log of start %s = %q", run, got)
		}
	}
	if err := d.RemoveLog("p__nb"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(d.pidDir, "*.log*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
