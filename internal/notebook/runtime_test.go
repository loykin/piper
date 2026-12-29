package notebook

import (
	"strings"
	"testing"

	"github.com/loykin/piper/internal/manifest"
)

func TestJupyterArgsConformance(t *testing.T) {
	baseURL := "/notebooks/demo/proxy/"
	token := "tok"
	rootDir := ContainerWorkDir
	port := 8888

	containerArgs := JupyterStartArgs(baseURL, token, rootDir, port)
	processArgs := JupyterLabArgs(baseURL, token, rootDir, port)

	if len(containerArgs) != len(processArgs)+1 {
		t.Fatalf("container args len = %d, process args len = %d", len(containerArgs), len(processArgs))
	}
	if containerArgs[0] != "start-notebook.py" {
		t.Fatalf("container entrypoint = %q", containerArgs[0])
	}
	joined := append([]string{containerArgs[0]}, processArgs...)
	foundTrust := false
	for _, arg := range joined {
		if arg == "--ServerApp.trust_xheaders=True" {
			foundTrust = true
			break
		}
	}
	if !foundTrust {
		t.Fatal("missing --ServerApp.trust_xheaders=True")
	}
	for i, want := range processArgs {
		if got := containerArgs[i+1]; got != want {
			t.Fatalf("arg[%d] mismatch: container %q process %q", i, got, want)
		}
	}
}

// Every driver runs every prepare step; a step names no backend, and a
// manifest that still has prepare.steps[].backend is rejected (ADR 0008).
func TestNotebookPrepareStepsRunOnEveryRuntime(t *testing.T) {
	spec := NotebookPrepareSpec{
		Steps: []NotebookPrepareStep{
			{Type: PrepareStepCommand, Command: []string{"uv", "pip", "install", "jupyterlab"}},
			{Type: PrepareStepCommand, Command: []string{"echo", "all"}},
		},
	}
	if commands := spec.Commands(); len(commands) != 2 || commands[0][0] != "uv" || commands[1][0] != "echo" {
		t.Fatalf("Commands() = %+v, want both in order", commands)
	}
	if commands := (*NotebookPrepareSpec)(nil).Commands(); commands != nil {
		t.Fatalf("nil Commands() = %+v, want nil", commands)
	}

	_, err := Parse([]byte("apiVersion: piper/v1\nkind: Notebook\nmetadata:\n  name: nb\nspec:\n  prepare:\n    steps:\n      - type: command\n        backend: docker\n        command: [echo, hi]\n"))
	if err == nil || !strings.Contains(err.Error(), "backend") {
		t.Fatalf("Parse() error = %v, want backend rejected as an unknown field", err)
	}
}

func TestNotebookValidateRejectsReservedNames(t *testing.T) {
	n := Notebook{Metadata: manifest.ObjectMeta{Name: "history"}}
	if err := n.Validate(); err == nil {
		t.Fatal("expected reserved-name error for notebook named history")
	}
}
