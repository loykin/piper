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
	for _, env := range []string{"", "/venv", "conda:ml"} {
		t.Run(env, func(t *testing.T) {
			cmd, _, err := launchCommand(req, env)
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

// The setup is part of the process: it runs what is missing, wherever the last
// one was stopped, and its failure is the server's, with pip's last line.
func TestSetupOfTheVenv(t *testing.T) {
	const python = `#!/bin/sh
bin=$(dirname "$0")
echo "$@" >> "$bin/calls"
case "$*" in
"-c import ipykernel") test -e "$bin/jupyter-lab" ;;
"-m pip --version") test -e "$bin/pip" ;;
"-m ensurepip"*) touch "$bin/pip" ;;
"-m pip install"*) test -z "$PIP_FAILS" || { echo "ERROR: no network"; exit 1; }
	printf '#!/bin/sh\necho serving\n' > "$bin/jupyter-lab"; chmod +x "$bin/jupyter-lab" ;;
esac
`
	for _, tc := range []struct {
		name, env    string
		pip          bool
		status, last string
		ensurepip    bool
	}{
		{name: "created", pip: true, status: notebook.StatusStopped, last: "serving"},
		{name: "stopped while it was created", status: notebook.StatusStopped, last: "serving", ensurepip: true},
		{name: "install fails", pip: true, env: "PIP_FAILS=1", status: notebook.StatusFailed, last: "ERROR: no network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, work := New(t.TempDir()), t.TempDir()
			bin := filepath.Join(work, ".venv", "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "python"), []byte(python), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.pip {
				if err := os.WriteFile(filepath.Join(bin, "pip"), nil, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			type exit struct{ status, last string }
			exited := make(chan exit, 1)
			if _, err := d.Start(t.Context(), notebookdriver.StartRequest{
				RuntimeName: "p__nb", Name: "nb", WorkDir: work, Port: 18888, Token: "tok", ExtraEnv: []string{tc.env},
				OnExit: func(status, last string) { exited <- exit{status, last} },
			}); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-exited:
				if got.status != tc.status {
					t.Fatalf("status = %q, want %q", got.status, tc.status)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the server did not exit")
			}
			if last := workloadlog.Last(func(emit func(workloadlog.Line) error) error {
				return d.Logs(t.Context(), "p__nb", "", false, emit)
			}); last != tc.last {
				t.Fatalf("last line = %q, want %q", last, tc.last)
			}
			calls, _ := os.ReadFile(filepath.Join(bin, "calls"))
			if got := strings.Contains(string(calls), "ensurepip"); got != tc.ensurepip {
				t.Fatalf("ensurepip ran = %v, calls:\n%s", got, calls)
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
			ExtraEnv: []string{"RUN=" + run}, OnExit: func(status, _ string) { exited <- status },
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
