//go:build e2e

package execplane

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	dockerclient "github.com/moby/moby/client"

	dockerinfra "github.com/loykin/piper/internal/docker"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/storage"
)

// TestE2E_DockerServingFromUpload deploys a ModelService whose model is an
// upload on the docker runtime (docs/design/project-isolation.md §2.1). The
// container serves $PIPER_MODEL_DIR over HTTP, so reading a file of the
// upload through the endpoint proves the upload's folder is what the
// container got, mounted read-only from the built-in store's own folder. The command
// uses $PIPER_MODEL_DIR directly (no shell), proving the docker driver
// expands run.command placeholders like baremetal and k8s. Needs a Docker
// daemon and PIPER_SERVING_DOCKER_E2E_IMAGE (an image with python, as the
// Docker serving driver e2e uses).
func TestE2E_DockerServingFromUpload(t *testing.T) {
	image := os.Getenv("PIPER_SERVING_DOCKER_E2E_IMAGE")
	if image == "" {
		t.Skip("set PIPER_SERVING_DOCKER_E2E_IMAGE to run Docker serving e2e")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Runtime: RuntimeConfig{
			Type:        RuntimeDocker,
			WorkloadURL: "http://host.docker.internal:8080",
			Docker:      DockerRuntimeConfig{Concurrency: 1},
		},
	})
	router := p.Handler(nil)
	projectID := project.DefaultID
	createTestUpload(t, router, projectID, "resnet50", uploadFilePart{"weights/model.txt", "docker-upload-bytes"})

	yaml := `apiVersion: piper/v1
kind: ModelService
metadata:
  name: docker-upload-svc
spec:
  model:
    from_upload: resnet50
  run:
    command: ["python", "-m", "http.server", "` + strconv.Itoa(port) + `", "--bind", "0.0.0.0", "--directory", "$PIPER_MODEL_DIR"]
    port: ` + strconv.Itoa(port) + `
    health_path: /
  driver:
    placement:
      runtime: docker
    docker:
      image: ` + image + `
`
	if rec := serve(router, deployRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	t.Cleanup(func() { _ = p.DeleteService(context.Background(), projectID, "docker-upload-svc") })

	deadline := time.Now().Add(2 * time.Minute)
	var svc *serving.Service
	for {
		svc, err = p.repos.Serving.Get(context.Background(), projectID, "docker-upload-svc")
		if err != nil {
			t.Fatal(err)
		}
		if svc != nil && svc.Status == serving.StatusRunning {
			break
		}
		if svc != nil && svc.Status == serving.StatusFailed {
			t.Fatalf("service failed: %s", svc.Reason)
		}
		if time.Now().After(deadline) {
			t.Fatalf("service did not reach running, last = %+v", svc)
		}
		time.Sleep(200 * time.Millisecond)
	}

	// The mount source is the upload's own folder under the built-in store
	// root (access.Planner.Model), read-only at /piper/model.
	dc, err := dockerinfra.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dc.Close() }()
	inspect, err := dc.ContainerInspect(context.Background(), "piper-serving-"+projectID+"__docker-upload-svc", dockerclient.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	upload, err := p.repos.Upload.GetByName(context.Background(), projectID, "resnet50")
	if err != nil || upload == nil {
		t.Fatalf("upload row = %+v, %v", upload, err)
	}
	wantSource := objectkey.LocalPath(p.store.(*storage.LocalStore).Root(), objectkey.Upload(projectID, upload.ID))
	mounts := inspect.Container.Mounts
	if len(mounts) != 1 || mounts[0].Source != wantSource || mounts[0].Destination != servingdriver.ContainerModelDir || mounts[0].RW {
		t.Fatalf("container mounts = %+v, want %s read-only at %s", mounts, wantSource, servingdriver.ContainerModelDir)
	}

	resp, err := http.Get(svc.Endpoint + "/weights/model.txt")
	if err != nil {
		t.Fatalf("read the model through the service: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "docker-upload-bytes" {
		t.Fatalf("model file through the container = %d %q, want the upload's bytes", resp.StatusCode, body)
	}

	if rec := serve(router, httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/services/docker-upload-svc", nil)); rec.Code != http.StatusNoContent {
		t.Fatalf("delete service = %d %s", rec.Code, rec.Body.String())
	}
}
