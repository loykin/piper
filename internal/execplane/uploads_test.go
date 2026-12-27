package execplane

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/loykin/piper/internal/workloadlog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/upload"
)

type uploadFilePart struct{ path, content string }

func uploadRequest(t *testing.T, projectID string, fields [][2]string, files []uploadFilePart) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		fw, err := w.CreateFormFile("files", f.path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(f.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/uploads", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

func serve(router http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func createTestUpload(t *testing.T, router http.Handler, projectID, name string, files ...uploadFilePart) {
	t.Helper()
	rec := serve(router, uploadRequest(t, projectID, [][2]string{{"name", name}}, files))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create upload %s: status = %d: %s", name, rec.Code, rec.Body.String())
	}
}

func TestUploadsLifecycle(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	projectID := project.DefaultID

	rec := serve(router, uploadRequest(t, projectID, [][2]string{{"name", "resnet50"}}, []uploadFilePart{
		{"model/config.json", "{}"},
		{"model/weights/part-1.bin", "0123456789"},
	}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var created upload.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "resnet50" || created.FileCount != 2 || created.SizeBytes != 12 || created.ID == "" {
		t.Fatalf("created = %+v", created)
	}

	// The second upload of a taken name is refused before anything is
	// written, and the first upload's files are untouched.
	rec = serve(router, uploadRequest(t, projectID, [][2]string{{"name", "resnet50"}}, []uploadFilePart{{"other.bin", "x"}}))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "upload resnet50 already exists; delete it or choose another name") {
		t.Fatalf("second create = %d %s, want 409 with the name message", rec.Code, rec.Body.String())
	}

	rec = serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads/resnet50", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d: %s", rec.Code, rec.Body.String())
	}
	var detail upload.DetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != created.ID || len(detail.Files) != 2 || detail.Files[0].Path != "model/config.json" || detail.Files[1].Path != "model/weights/part-1.bin" || detail.Files[1].Size != 10 {
		t.Fatalf("detail = %+v", detail)
	}

	rec = serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads/resnet50/files/model/weights/part-1.bin", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "0123456789" {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "part-1.bin") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	rec = serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads/resnet50/files/missing.bin", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("download missing file = %d", rec.Code)
	}

	rec = serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads?limit=10", nil))
	var list []upload.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list) != 1 || rec.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("list = %d %s (total %q)", rec.Code, rec.Body.String(), rec.Header().Get("X-Total-Count"))
	}

	rec = serve(router, httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/uploads/resnet50", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if objs, err := p.store.List(context.Background(), objectkey.Upload(projectID, created.ID), ""); err != nil || len(objs) != 0 {
		t.Fatalf("objects after delete = %v, %v", objs, err)
	}
	for _, path := range []string{"/uploads/resnet50", "/uploads/resnet50/files/model/config.json"} {
		if rec := serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+path, nil)); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s after delete = %d", path, rec.Code)
		}
	}
	if rec := serve(router, httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/uploads/resnet50", nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d", rec.Code)
	}

	// The name is free again, and the new upload gets a new id.
	createTestUpload(t, router, projectID, "resnet50", uploadFilePart{"weights.bin", "v2"})
	again, err := p.repos.Upload.GetByName(context.Background(), projectID, "resnet50")
	if err != nil || again == nil || again.ID == created.ID {
		t.Fatalf("re-created upload = %+v, %v; want a new id", again, err)
	}
}

func TestUploadCreateRejectsBadInput(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	projectID := project.DefaultID
	file := []uploadFilePart{{"a.bin", "a"}}
	cases := []struct {
		name   string
		fields [][2]string
		files  []uploadFilePart
		want   string
	}{
		{"dot-dot path", [][2]string{{"name", "m1"}}, []uploadFilePart{{"../escape.bin", "x"}}, "is not allowed"},
		{"nested dot-dot path", [][2]string{{"name", "m2"}}, []uploadFilePart{{"dir/../../escape.bin", "x"}}, "is not allowed"},
		{"repeated path", [][2]string{{"name", "m3"}}, []uploadFilePart{{"dir/a.bin", "x"}, {"dir//a.bin", "y"}}, "given more than once"},
		{"bad name", [][2]string{{"name", "Bad/Name"}}, file, "invalid upload name"},
		{"no name", nil, file, "name field must come before"},
		{"no files", [][2]string{{"name", "m4"}}, nil, "at least one file"},
		{"unknown field", [][2]string{{"name", "m5"}, {"key", "x"}}, file, "unexpected form field"},
	}
	for _, tc := range cases {
		rec := serve(router, uploadRequest(t, projectID, tc.fields, tc.files))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: %d %s, want 400 containing %q", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if list, err := p.repos.Upload.List(context.Background(), projectID, 0, 0); err != nil || len(list) != 0 {
		t.Fatalf("rows after rejected uploads = %+v, %v", list, err)
	}
}

// recordingServiceDriver serves nothing; it records what the manager asked
// of it so a test can tell whether a running version was touched.
type recordingServiceDriver struct {
	mu      sync.Mutex
	deploys []serving.ResolvedModel
	stops   int
}

func (d *recordingServiceDriver) ValidateSpec(serving.ModelService) error { return nil }

func (d *recordingServiceDriver) Deploy(_ context.Context, spec serving.ModelService, model serving.ResolvedModel, yaml string) (*serving.Service, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deploys = append(d.deploys, model)
	return &serving.Service{Status: serving.StatusRunning, Endpoint: "http://127.0.0.1:1", YAML: yaml}, nil
}
func (*recordingServiceDriver) Logs(context.Context, *serving.Service, string, bool, func(workloadlog.Line) error) error {
	return nil
}
func (*recordingServiceDriver) RemoveLog(context.Context, *serving.Service) error { return nil }
func (d *recordingServiceDriver) Stop(context.Context, *serving.Service) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stops++
	return nil
}
func (d *recordingServiceDriver) counts() (int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.deploys), d.stops
}

func newServiceModelTestPiper(t *testing.T) (*App, *recordingServiceDriver, http.Handler) {
	t.Helper()
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	driver := &recordingServiceDriver{}
	p.serving.manager = serving.NewWithStatusSink(p.repos.Serving, driver, nil)
	return p, driver, p.Handler(nil)
}

func serviceYAML(name, model string) string {
	return `apiVersion: piper/v1
kind: ModelService
metadata:
  name: ` + name + `
spec:
  model:
` + model + `
  run:
    command: [serve]
    port: 8000
`
}

func replaceRequest(projectID, yaml string) *http.Request {
	req := deployRequest(projectID, yaml)
	req.URL.RawQuery = "replace=true"
	return req
}

func deployRequest(projectID, yaml string) *http.Request {
	body, _ := json.Marshal(map[string]string{"yaml": yaml})
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/services", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// A from_upload service gets the upload's folder, keeps serving it, and a
// Restart without the upload answers 400 and does not touch the running
// version (§7 A5).
func TestServiceFromUploadRestartWithoutUpload(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	projectID := project.DefaultID
	createTestUpload(t, router, projectID, "resnet50", uploadFilePart{"weights/w.bin", "weights"})

	rec := serve(router, deployRequest(projectID, serviceYAML("predictor", "    from_upload: resnet50")))
	if rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	model := driver.deploys[0]
	if model.RunID != "" || model.Fetch != nil || !strings.Contains(filepath.ToSlash(model.HostDir), "/projects/"+projectID+"/uploads/") {
		t.Fatalf("resolved model = %+v", model)
	}
	if data, err := os.ReadFile(filepath.Join(model.HostDir, "weights", "w.bin")); err != nil || string(data) != "weights" {
		t.Fatalf("model folder %s: %q, %v", model.HostDir, data, err)
	}
	svc, err := p.repos.Serving.Get(context.Background(), projectID, "predictor")
	if err != nil || svc == nil || svc.Artifact != "upload:resnet50" {
		t.Fatalf("service row = %+v, %v", svc, err)
	}

	// The upload's delete refuses while the service names it, so only a lost
	// row can leave the service without its upload.
	if rec := serve(router, httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/uploads/resnet50", nil)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "predictor") {
		t.Fatalf("delete a served upload = %d %s, want 409 naming the service", rec.Code, rec.Body.String())
	}
	u, err := p.repos.Upload.GetByName(context.Background(), projectID, "resnet50")
	if err != nil || u == nil {
		t.Fatalf("upload = %+v, %v", u, err)
	}
	if err := p.repos.Upload.Delete(context.Background(), projectID, u.ID); err != nil {
		t.Fatal(err)
	}
	rec = serve(router, httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/services/predictor/restart", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"upload resnet50 not found"`) {
		t.Fatalf("restart = %d %s, want 400 upload resnet50 not found", rec.Code, rec.Body.String())
	}
	if deploys, stops := driver.counts(); deploys != 1 || stops != 0 {
		t.Fatalf("driver deploys=%d stops=%d after a failed restart, want 1 and 0", deploys, stops)
	}
}

// A redeploy naming an artifact with no objects answers 400 before the
// running version is stopped (§7 A5).
func TestServiceRedeployWithMissingArtifactKeepsRunningVersion(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	projectID := project.DefaultID
	createTestUpload(t, router, projectID, "base", uploadFilePart{"w.bin", "w"})
	if rec := serve(router, deployRequest(projectID, serviceYAML("predictor", "    from_upload: base"))); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	if err := p.repos.Run.Create(context.Background(), &run.Run{ID: "run-1", ProjectID: projectID, PipelineName: "train", Status: run.StatusSuccess, StartedAt: time.Now().UTC(), PipelineYAML: "x", ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}

	artifact := "    from_artifact: {pipeline: train, step: fit, artifact: model, run: latest}"
	rec := serve(router, replaceRequest(projectID, serviceYAML("predictor", artifact)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "model train/fit/model of run run-1 not found") {
		t.Fatalf("redeploy = %d %s, want 400 model not found", rec.Code, rec.Body.String())
	}
	if deploys, stops := driver.counts(); deploys != 1 || stops != 0 {
		t.Fatalf("driver deploys=%d stops=%d, want the running version untouched", deploys, stops)
	}

	// With the artifact present the same redeploy replaces the version.
	if err := p.store.Put(context.Background(), objectkey.Artifact(projectID, "run-1", "fit", "model")+"/w.bin", strings.NewReader("w"), 1); err != nil {
		t.Fatal(err)
	}
	if rec := serve(router, replaceRequest(projectID, serviceYAML("predictor", artifact))); rec.Code != http.StatusCreated {
		t.Fatalf("redeploy with artifact = %d %s", rec.Code, rec.Body.String())
	}
	if deploys, stops := driver.counts(); deploys != 2 || stops != 1 || driver.deploys[1].RunID != "run-1" {
		t.Fatalf("driver deploys=%d stops=%d model=%+v", deploys, stops, driver.deploys[1])
	}
}

// An explicit from_artifact.run of another project is not found, even
// though its objects exist (A8).
func TestServiceFromArtifactOfAnotherProjectIsNotFound(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	ctx := context.Background()
	if err := p.seedProject(ctx, "project-b"); err != nil {
		t.Fatal(err)
	}
	if err := p.repos.Run.Create(ctx, &run.Run{ID: "run-b", ProjectID: "project-b", PipelineName: "train", Status: run.StatusSuccess, StartedAt: time.Now().UTC(), PipelineYAML: "x", ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	if err := p.store.Put(ctx, objectkey.Artifact("project-b", "run-b", "fit", "model")+"/w.bin", strings.NewReader("w"), 1); err != nil {
		t.Fatal(err)
	}

	rec := serve(router, deployRequest(project.DefaultID, serviceYAML("thief", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: run-b}")))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "model train/fit/model of run run-b not found") {
		t.Fatalf("deploy = %d %s, want 400 not found", rec.Code, rec.Body.String())
	}
	if rec := serve(router, deployRequest("project-b", serviceYAML("owner", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: run-b}"))); rec.Code != http.StatusCreated {
		t.Fatalf("deploy in the owning project = %d %s", rec.Code, rec.Body.String())
	}
	if deploys, _ := driver.counts(); deploys != 1 {
		t.Fatalf("driver deploys = %d, want only the owning project's", deploys)
	}
}

// An upload of a project is not readable through another project.
func TestUploadIsScopedToItsProject(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	if err := p.seedProject(context.Background(), "project-b"); err != nil {
		t.Fatal(err)
	}
	createTestUpload(t, router, project.DefaultID, "secret", uploadFilePart{"k.bin", "k"})
	for _, path := range []string{"/uploads/secret", "/uploads/secret/files/k.bin"} {
		rec := serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/project-b"+path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s from another project = %d", path, rec.Code)
		}
	}
	// The same name is free in the other project.
	createTestUpload(t, router, "project-b", "secret", uploadFilePart{"k.bin", "other"})
}
