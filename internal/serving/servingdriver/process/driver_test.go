package process

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/loykin/piper/internal/hostserver"
	hostprocess "github.com/loykin/piper/internal/hostserver/process"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving/servingdriver"
)

// A host process needs nothing from the driver blocks and serves the host
// folder itself.
func TestValidateSpecAndModelDir(t *testing.T) {
	d := New(nil)
	if err := d.ValidateSpec(manifest.DriverSpec{}); err != nil {
		t.Fatal(err)
	}
	if err := d.ValidateSpec(manifest.DriverSpec{Placement: manifest.PlacementSpec{Runtime: "docker"}}); err == nil {
		t.Fatal("docker placement accepted")
	}
	if got := d.ModelDir("/host/model"); got != "/host/model" {
		t.Fatalf("ModelDir = %q, want the host folder", got)
	}
}

// The process gets the command, the env and the GPUs of the service.
func TestRun(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	exited := make(chan hostserver.Exit, 1)
	if err := New(hostprocess.New(t.TempDir())).Run(t.Context(), hostserver.Server{ProjectID: "p", Name: "s", Port: 18080}, servingdriver.RunRequest{
		Driver:  manifest.DriverSpec{Process: &manifest.DriverProcessSpec{GPUs: "1"}},
		Command: []string{"sh", "-c", "$SCRIPT"}, // the supervisor expands it, once
		Env:     map[string]string{"MODEL": "iris", "SCRIPT": `printf %s "$MODEL:$CUDA_VISIBLE_DEVICES" > ` + out},
	}, func(e hostserver.Exit) { exited <- e }); err != nil {
		t.Fatal(err)
	}
	if e := <-exited; e.Failed {
		t.Fatalf("exit = %+v", e)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "iris:1" {
		t.Fatalf("got %q, %v", got, err)
	}
}
