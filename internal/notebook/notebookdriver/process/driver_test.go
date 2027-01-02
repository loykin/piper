package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/notebookdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// The baremetal Jupyter listens on a host port, so it must require the
// per-start token like the docker and k8s drivers; Piper's proxy injects it.
func TestProcessLaunchCommandRequiresToken(t *testing.T) {
	req := notebookdriver.RunRequest{
		BaseURL: "/notebooks/demo/proxy/",
		WorkDir: "/work/demo",
		Token:   "tok-123",
	}
	for _, env := range []string{"/venv", "conda:ml"} {
		t.Run(env, func(t *testing.T) {
			cmd, err := launchCommand(req, env, 18888)
			if err != nil {
				t.Fatal(err)
			}
			script := strings.Join(cmd, " ")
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
		name, env string
		pip       bool
		want      hostserver.Exit
		ensurepip bool
	}{
		{name: "created", pip: true, want: hostserver.Exit{}},
		{name: "stopped while it was created", want: hostserver.Exit{}, ensurepip: true},
		{name: "install fails", pip: true, env: "PIP_FAILS=1", want: hostserver.Exit{Failed: true, LastLine: "ERROR: no network"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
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
			engine := hostprocess.New(t.TempDir())
			exited := make(chan hostserver.Exit, 1)
			if err := New(engine).Run(t.Context(), hostserver.Server{ProjectID: "p", Name: "nb", Port: 18888}, notebookdriver.RunRequest{
				WorkDir: work, Token: "tok", ExtraEnv: []string{tc.env},
			}, func(e hostserver.Exit) { exited <- e }); err != nil {
				t.Fatal(err)
			}
			if got := enginetest.WaitExit(t, exited); got != tc.want {
				t.Fatalf("exit = %+v, want %+v", got, tc.want)
			}
			last := workloadlog.Last(func(emit func(workloadlog.Line) error) error {
				return engine.Logs(t.Context(), "p", "nb", "", false, emit)
			})
			if !tc.want.Failed && last != "serving" {
				t.Fatalf("last line = %q, want that of the server", last)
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
	d := New(nil)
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

// The environment is told to the caller before the start, which may take minutes.
func TestEnv(t *testing.T) {
	d := New(nil)
	var spec notebook.Notebook
	if got := d.Env(spec, "/work"); got != "/work/.venv" {
		t.Fatalf("env = %q", got)
	}
	spec.Spec.Driver.Process = &manifest.NotebookProcessSpec{Env: "conda:ml"}
	if got := d.Env(spec, "/work"); got != "conda:ml" {
		t.Fatalf("env = %q", got)
	}
}
