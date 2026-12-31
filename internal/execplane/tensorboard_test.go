package execplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/tensorboard"
)

// tensorBoardYAML serves the folder with a plain file server in place of TensorBoard.
func tensorBoardYAML(name, run, driver string) string {
	return `apiVersion: piper/v1
kind: TensorBoard
metadata: {name: ` + name + `}
spec:
  logs:
    from_artifact: {pipeline: train, step: fit, artifact: model, run: ` + run + `}
  run:
    prepare: [[ln, -s, $PIPER_LOG_DIR, files]]
    command: [python3, -m, http.server, $PIPER_SERVICE_PORT, --bind, 127.0.0.1, --directory, files]
  driver: ` + driver + "\n"
}

// On the real baremetal runtime: a TensorBoard and a service of one name run side by
// side, the page is reached through the proxy, a restart keeps the run it shows, and
// delete takes only the TensorBoard.
func TestTensorBoardLifecycle(t *testing.T) {
	ctx := context.Background()
	const name = "same"
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	router := p.Handler(nil)
	projectID := project.DefaultID
	seed := func(runID string, at time.Time) {
		seedArtifactRun(t, p, projectID, runID, at)
		if err := p.store.Put(ctx, objectkey.Artifact(projectID, runID, "fit", "model")+"/run.txt", strings.NewReader(runID), -1); err != nil {
			t.Fatal(err)
		}
	}
	do := func(method, path, yaml string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"yaml": yaml})
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		return serve(router, req)
	}
	api, page := "/api/projects/"+projectID, "/projects/"+projectID+"/tensorboards/"+name+"/proxy/"
	expect := func(method, path, yaml string, code int, contains string) {
		t.Helper()
		if rec := do(method, path, yaml); rec.Code != code || !strings.Contains(rec.Body.String(), contains) {
			t.Fatalf("%s %s = %d %s, want %d with %q", method, path, rec.Code, rec.Body.String(), code, contains)
		}
	}
	running := func() *tensorboard.TensorBoard {
		t.Helper()
		var tb *tensorboard.TensorBoard
		waitFor(t, func() bool {
			tb, _ = p.repos.TensorBoard.Get(ctx, projectID, name)
			return tb != nil && tb.Status == tensorboard.StatusRunning && tb.Endpoint != ""
		})
		return tb
	}

	// Logs that do not exist, and a kind that is not this one, leave nothing behind.
	expect(http.MethodPost, api+"/tensorboards", tensorBoardYAML(name, "latest", "{}"), http.StatusBadRequest, "artifact train/fit/model not found")
	expect(http.MethodPost, api+"/tensorboards", serviceYAML(name, "    from_upload: x"), http.StatusBadRequest, "parse TensorBoard YAML")
	expect(http.MethodGet, api+"/tensorboards", "", http.StatusOK, "[]")

	t0 := time.Now().UTC().Add(-time.Hour)
	seed("run-1", t0)
	service := strings.Replace(strings.Replace(tensorBoardYAML(name, "latest", "{}"), "TensorBoard", "ModelService", 1), "logs:", "model:", 1)
	service = strings.Replace(service, "$PIPER_LOG_DIR", "$PIPER_MODEL_DIR", 1)
	expect(http.MethodPost, api+"/services", service, http.StatusCreated, name)
	expect(http.MethodPost, api+"/tensorboards", tensorBoardYAML(name, "latest", "{}"), http.StatusCreated, `"run_id":"run-1"`)
	t.Cleanup(func() {
		_ = p.serving.manager.Delete(ctx, projectID, name)
		_ = p.tensorboards.Delete(ctx, projectID, name)
	})
	expect(http.MethodPost, api+"/tensorboards", tensorBoardYAML(name, "latest", "{}"), http.StatusConflict, "tensorboard_exists")
	running()
	expect(http.MethodGet, page+"run.txt", "", http.StatusOK, "run-1")

	seed("run-2", t0.Add(time.Minute))
	expect(http.MethodPost, api+"/tensorboards/"+name+"/restart", "", http.StatusNoContent, "")
	if tb := running(); tb.RunID != "run-1" {
		t.Fatalf("restart moved it to %s", tb.RunID)
	}
	expect(http.MethodGet, page+"run.txt", "", http.StatusOK, "run-1")
	expect(http.MethodGet, api+"/tensorboards/"+name+"/logs", "", http.StatusOK, "")

	expect(http.MethodDelete, api+"/tensorboards/"+name, "", http.StatusNoContent, "")
	expect(http.MethodGet, page, "", http.StatusNotFound, "")
	expect(http.MethodDelete, api+"/tensorboards/"+name, "", http.StatusNotFound, "")
	waitFor(t, func() bool {
		rec := do(http.MethodGet, "/projects/"+projectID+"/services/predict/"+name+"/run.txt", "")
		return rec.Code == http.StatusOK && rec.Body.String() == "run-1"
	})
}

// A restart whose files are gone answers 400 and stops nothing.
func TestTensorBoardRestartWithoutItsRun(t *testing.T) {
	ctx := context.Background()
	p, _, router := newServiceModelTestPiper(t)
	driver := &recordingServiceDriver{}
	p.tensorboards = tensorboard.NewManager(p.repos.TensorBoard, driver, tensorboard.NewStatusSink(p.repos.TensorBoard))
	projectID := project.DefaultID
	seedArtifactRun(t, p, projectID, "run-1", time.Now())
	if err := p.files.DeleteRun(ctx, projectID, "run-1"); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: projectID, Name: "gone", RunID: "run-1",
		Status: tensorboard.StatusRunning, YAML: tensorBoardYAML("gone", "latest", "{}")}); err != nil {
		t.Fatal(err)
	}
	seedArtifactRun(t, p, projectID, "run-2", time.Now())
	rec := serve(router, httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/tensorboards/gone/restart", nil))
	if deploys, stops := driver.counts(); rec.Code != http.StatusBadRequest || deploys+stops != 0 {
		t.Fatalf("restart = %d %s, deploys %d, stops %d", rec.Code, rec.Body.String(), deploys, stops)
	}
}

// On k8s its objects carry their own label and names.
func TestTensorBoardK8sObjects(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{
		Type: RuntimeK8s, WorkloadURL: "http://piper.piper.svc:8080",
		K8s: K8sRuntimeConfig{Client: client, Namespaces: []string{"ns"}, PipelineRunnerImage: "piper:test"},
	}})
	seedArtifactRun(t, p, project.DefaultID, "run-1", time.Now())
	if _, err := p.startTensorBoard(ctx, project.DefaultID, []byte(tensorBoardYAML("tb", "run-1", "{k8s: {image: tb, namespace: ns}}"))); err != nil {
		t.Fatal(err)
	}
	var dep appsv1.Deployment
	waitFor(t, func() bool {
		list, err := client.AppsV1().Deployments("ns").List(ctx, metav1.ListOptions{})
		if err != nil || len(list.Items) != 1 {
			return false
		}
		dep = list.Items[0]
		return true
	})
	if want := "piper-tb-" + project.DefaultID + "--tb"; dep.Name != want {
		t.Errorf("deployment %q, want %q", dep.Name, want)
	}
	main := dep.Spec.Template.Spec.Containers[0]
	env := map[string]string{}
	for _, e := range main.Env {
		env[e.Name] = e.Value
	}
	if env["PIPER_LOG_DIR"] != "/piper/logs" || env["PIPER_MODEL_DIR"] != "" {
		t.Errorf("env = %v", env)
	}
	if err := p.tensorboards.Delete(ctx, project.DefaultID, "tb"); err != nil {
		t.Fatal(err)
	}
	if list, _ := client.AppsV1().Deployments("ns").List(ctx, metav1.ListOptions{}); len(list.Items) != 0 {
		t.Errorf("%d deployments after delete", len(list.Items))
	}
}
