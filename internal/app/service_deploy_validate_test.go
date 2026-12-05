package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/loykin/piper/pkg/project"
)

// A from_uri redeploy the serving manager rejects must not download into, or
// even create, the service's model directory: a running version of the
// service serves from that directory.
func TestDeployServiceValidatesBeforeDownloadingModel(t *testing.T) {
	var hits atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("new-model"))
	}))
	defer model.Close()

	cfg := DefaultConfig()
	cfg.OutputDir = t.TempDir()
	cfg.Storage.Disabled = true
	p := newTestPiper(t, cfg)

	// Rejected by the manager: this installation is baremetal, the spec
	// asks for docker.
	yaml := `apiVersion: piper/v1
kind: ModelService
metadata:
  name: predictor
spec:
  model:
    from_uri: ` + model.URL + `/model.pkl
  driver:
    placement:
      runtime: docker
    docker:
      image: python:3.12
  run:
    command: [python, serve.py]
    port: 8000
`
	if _, err := p.DeployService(context.Background(), project.DefaultID, []byte(yaml)); err == nil {
		t.Fatal("DeployService accepted a spec placed on a runtime this installation does not run")
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("model URI fetched %d time(s) for a rejected spec", n)
	}
	if _, err := os.Stat(p.modelDir("predictor")); !os.IsNotExist(err) {
		t.Fatalf("model directory touched for a rejected spec: stat err = %v", err)
	}
}
