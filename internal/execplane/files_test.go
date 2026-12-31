package execplane

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

const filesProject = project.DefaultID

func filesPath(path string) string { return "/api/projects/" + filesProject + "/files" + path }

func putFile(t *testing.T, p *App, key string) {
	t.Helper()
	if err := p.store.Put(context.Background(), key, strings.NewReader("data"), 4); err != nil {
		t.Fatal(err)
	}
}

func stored(t *testing.T, p *App, key string) bool {
	t.Helper()
	objs, err := p.store.List(context.Background(), key, "")
	if err != nil {
		t.Fatal(err)
	}
	return len(objs) > 0
}

// seedRun stores a run that started and, unless status is running, ended age
// ago, and two artifacts of it.
func seedRun(t *testing.T, p *App, id, status string, age time.Duration) {
	t.Helper()
	started := time.Now().UTC().Add(-age)
	r := &run.Run{ID: id, ProjectID: filesProject, PipelineName: "iris", Status: run.StatusRunning, StartedAt: started, PipelineYAML: "x", ParamsJSON: "{}"}
	if err := p.repos.Run.Create(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if status != run.StatusRunning {
		if applied, err := p.repos.Run.FinalizeStatusCAS(context.Background(), filesProject, id, status, &started); err != nil || !applied {
			t.Fatalf("end run %s = %v, %v", id, applied, err)
		}
	}
	putFile(t, p, objectkey.Artifact(filesProject, id, "train", "model")+"/model.json")
	putFile(t, p, objectkey.Artifact(filesProject, id, "train", "report")+"/report.html")
}

func seedService(t *testing.T, p *App, name, status, runID, label string) {
	t.Helper()
	now := time.Now().UTC()
	if err := p.repos.Serving.Upsert(context.Background(), &serving.Service{ProjectID: filesProject, Name: name, RunID: runID, Artifact: label, Status: status, YAML: "x", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func listEntries(t *testing.T, router http.Handler, query string) []FileEntry {
	t.Helper()
	rec := serve(router, httptest.NewRequest(http.MethodGet, filesPath(query), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list %s = %d %s", query, rec.Code, rec.Body.String())
	}
	var entries []FileEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func paths(entries []FileEntry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Path)
	}
	return strings.Join(out, " ")
}

func deletePath(router http.Handler, path string) *httptest.ResponseRecorder {
	return serve(router, httptest.NewRequest(http.MethodDelete, filesPath("/"+path), nil))
}

// The browser lists one level of what begins with the prefix, paged, on the store as it is.
func TestFilesList(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	if got := listEntries(t, router, ""); len(got) != 0 {
		t.Fatalf("new project = %+v, want nothing", got)
	}
	const at = "-20261228-101307-0000000"
	iris1, irisRuns := "runs/iris/iris"+at+"1/", "runs/iris/iris"+at+"1/ runs/iris/iris"+at+"2/"
	for _, id := range []string{"iris" + at + "2", "iris" + at + "1", "iris-v2" + at + "3", "wine" + at + "4"} {
		seedRun(t, p, id, run.StatusSuccess, time.Hour)
	}
	putFile(t, p, objectkey.Project(filesProject)+"notes.txt")

	for query, want := range map[string]string{
		"":                               "runs/ notes.txt",
		"?prefix=runs/":                  "runs/iris-v2/ runs/iris/ runs/wine/",
		"?prefix=runs/iris":              "runs/iris-v2/ runs/iris/",
		"?prefix=runs/iris/":             irisRuns,
		"?prefix=no":                     "notes.txt",
		"?prefix=runs/none/":             "",
		"?prefix=" + iris1 + "train/":    iris1 + "train/model/ " + iris1 + "train/report/",
		"?prefix=runs/&limit=1&offset=2": "runs/wine/",
	} {
		if got := paths(listEntries(t, router, query)); got != want {
			t.Errorf("list %q = %q, want %q", query, got, want)
		}
	}
	for _, e := range listEntries(t, router, "") {
		if e.IsDir != e.ModifiedAt.IsZero() || e.IsDir != (e.Size == 0) {
			t.Errorf("%+v: a file has a size and a time, a folder neither", e)
		}
	}
	rec := serve(router, httptest.NewRequest(http.MethodGet, filesPath("?prefix=runs/&limit=1"), nil))
	if rec.Header().Get("X-Total-Count") != "3" {
		t.Errorf("total = %q, want 3", rec.Header().Get("X-Total-Count"))
	}
	if rec := serve(router, httptest.NewRequest(http.MethodGet, filesPath("?prefix=runs/../../other"), nil)); rec.Code != http.StatusBadRequest {
		t.Errorf("a prefix with .. = %d, want 400", rec.Code)
	}
}

// A file is uploaded, replaced, read and deleted by its path, wherever it is;
// a folder is deleted with what is in it and nothing beside it.
func TestFilesPutGetDelete(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		return serve(router, httptest.NewRequest(method, filesPath("/"+path), strings.NewReader(body)))
	}
	for _, tc := range []struct {
		method, path, body string
		code               int
		answer             string
	}{
		{http.MethodPut, "uploads/iris/model.json", "one", http.StatusNoContent, ""},
		{http.MethodPut, "uploads/iris/model.json", "two", http.StatusNoContent, ""},
		{http.MethodGet, "uploads/iris/model.json", "", http.StatusOK, "two"},
		{http.MethodPut, "uploads/iris-2/w.bin", "w", http.StatusNoContent, ""},
		{http.MethodPut, "top.txt", "", http.StatusNoContent, ""},
		{http.MethodPut, "uploads/iris/", "x", http.StatusBadRequest, ""},
		{http.MethodPut, "a/../../b", "x", http.StatusBadRequest, ""},
		{http.MethodDelete, "", "", http.StatusBadRequest, ""},
		{http.MethodDelete, "uploads/iri", "", http.StatusNotFound, ""},
		{http.MethodDelete, "uploads/iris", "", http.StatusNoContent, ""},
		{http.MethodGet, "uploads/iris/model.json", "", http.StatusNotFound, ""},
		{http.MethodGet, "uploads/iris-2/w.bin", "", http.StatusOK, "w"},
	} {
		rec := do(tc.method, tc.path, tc.body)
		if rec.Code != tc.code || tc.answer != "" && rec.Body.String() != tc.answer {
			t.Errorf("%s %s = %d %q, want %d %q", tc.method, tc.path, rec.Code, rec.Body.String(), tc.code, tc.answer)
		}
	}
	// A folder put under uploads/ is a model: there is no second record.
	rec := serve(router, httptest.NewRequest(http.MethodGet, "/api/projects/"+filesProject+"/uploads", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"iris-2"`) || strings.Contains(rec.Body.String(), `"name":"iris"`) {
		t.Errorf("uploads = %d %s, want iris-2 alone", rec.Code, rec.Body.String())
	}
}

// The same path in another project is another file.
func TestFilesOfAnotherProjectAreUntouched(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	if err := p.seedProject(context.Background(), "project-b"); err != nil {
		t.Fatal(err)
	}
	putFile(t, p, objectkey.Project("project-b")+"runs/r1/w.bin")
	if rec := serve(router, httptest.NewRequest(http.MethodPut, filesPath("/runs/r1/w.bin"), strings.NewReader("mine"))); rec.Code != http.StatusNoContent {
		t.Fatalf("put = %d", rec.Code)
	}
	if rec := deletePath(router, "runs"); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if objs, err := p.store.List(context.Background(), objectkey.Project("project-b"), ""); err != nil || len(objs) != 1 {
		t.Fatalf("project-b files = %v, %v", objs, err)
	}
}

// Retention keeps a run that a service or a TensorBoard uses, record and files, by
// every rule that deletes runs or artifacts.
// The path is one name with backslashes in it, not a way to the other project.
func TestFilesBackslashStaysInTheProject(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	other := objectkey.Project("other") + "secret.txt"
	putFile(t, p, other)
	path := filesPath("/..%5Cother%5Csecret.txt")
	if rec := serve(router, httptest.NewRequest(http.MethodGet, path, nil)); rec.Code != http.StatusNotFound {
		t.Errorf("GET = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := serve(router, httptest.NewRequest(http.MethodPut, path, strings.NewReader("changed"))); rec.Code != http.StatusNoContent {
		t.Errorf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(router, httptest.NewRequest(http.MethodDelete, path, nil)); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d %s", rec.Code, rec.Body.String())
	}
	rc, err := p.store.Get(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if body, _ := io.ReadAll(rc); string(body) != "data" {
		t.Errorf("the other project's file = %q", body)
	}
}

func work(p *App, runID string) string {
	return objectkey.StepWorkspace(objectkey.WorkRoot(p.cfg.OutputDir), filesProject, runID, "train")
}

// A run without its files is there to read and to run again; what needs the
// files is refused, and nothing that serves is stopped for it.
func TestARunWithoutItsFiles(t *testing.T) {
	ctx := context.Background()
	p, driver, router := newServiceModelTestPiper(t)
	p.tensorboards = tensorboard.NewManager(p.repos.TensorBoard, driver, tensorboard.NewStatusSink(p.repos.TensorBoard))
	seedArtifactRun(t, p, project.DefaultID, "run-1", time.Now().Add(-time.Hour))
	if _, err := p.repos.DB().Exec(`UPDATE runs SET status='failed', deletion='files_done'`); err != nil {
		t.Fatal(err)
	}
	api := "/api/projects/" + project.DefaultID
	post := func(path, yaml string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"yaml": yaml})
		req := httptest.NewRequest(http.MethodPost, api+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return serve(router, req)
	}
	for path, yaml := range map[string]string{
		"/services":         serviceYAML("s", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: run-1}"),
		"/tensorboards":     tensorBoardYAML("t", "run-1", "{}"),
		"/runs/run-1/retry": "",
	} {
		if rec := post(path, yaml); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "files of the run are deleted") {
			t.Errorf("POST %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if deploys, stops := driver.counts(); deploys+stops != 0 {
		t.Errorf("deploys %d, stops %d", deploys, stops)
	}
	if r, err := p.repos.Run.Get(ctx, project.DefaultID, "run-1"); err != nil || r == nil || r.Status != run.StatusFailed {
		t.Errorf("run = %+v, %v", r, err)
	}
}

func TestRetentionKeepsRunsInUse(t *testing.T) {
	ctx := context.Background()
	for name, retention := range map[string]RetentionConfig{
		"run_ttl":      {RunTTL: time.Hour},
		"artifact_ttl": {ArtifactTTL: time.Hour},
		"max_runs":     {},
	} {
		t.Run(name, func(t *testing.T) {
			p := newTestPiper(t, Config{OutputDir: t.TempDir(), Retention: retention})
			if name == "max_runs" {
				now := time.Now().UTC()
				if err := p.repos.PipelineTemplate.Create(ctx, &template.Template{ProjectID: filesProject, ID: "tpl", Name: "iris", Version: 1, YAML: "x", CreatedAt: now}); err != nil {
					t.Fatal(err)
				}
				if err := p.repos.Schedule.Create(ctx, &schedule.Schedule{ProjectID: filesProject, ID: "sch", Name: "s", VersionID: "tpl", ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", MaxRuns: 1, NextRunAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			for id, age := range map[string]time.Duration{"newest": time.Minute, "served": 3 * time.Hour, "stopped": 4 * time.Hour, "shown": 4 * time.Hour, "kept": 5 * time.Hour, "old": 5 * time.Hour} {
				seedRun(t, p, id, run.StatusSuccess, age)
				putStepLog(t, p, id, "train", 1, "hello")
				if err := os.MkdirAll(work(p, id), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := p.stats.Metrics.AppendMetrics(ctx, []statsstore.MetricPoint{{ProjectID: filesProject, RunID: id, StepName: "train", Key: "loss", Value: 1, Ts: time.Now()}}); err != nil {
					t.Fatal(err)
				}
			}
			if name == "max_runs" {
				if _, err := p.repos.DB().Exec(`UPDATE runs SET schedule_id='sch'`); err != nil {
					t.Fatal(err)
				}
			}
			seedService(t, p, "live", serving.StatusRunning, "served", "train/model")
			seedService(t, p, "off", serving.StatusStopped, "stopped", "train/model")
			if err := p.repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: filesProject, Name: "tb", RunID: "shown", Status: tensorboard.StatusStopped}); err != nil {
				t.Fatal(err)
			}
			if err := p.repos.Run.SetKeep(ctx, filesProject, "kept", true); err != nil {
				t.Fatal(err)
			}
			p.retention.Run(ctx)
			for id, keep := range map[string]bool{"kept": true, "newest": true, "served": true, "stopped": true, "shown": true, "old": false} {
				if got := stored(t, p, objectkey.Run(filesProject, id)); got != keep {
					t.Errorf("files of %s kept = %v, want %v", id, got, keep)
				}
				if got := stored(t, p, objectkey.StepLog(filesProject, id, "train", 1)); got != keep {
					t.Errorf("log of %s kept = %v, want %v", id, got, keep)
				}
				if _, err := os.Stat(work(p, id)); (err == nil) != keep {
					t.Errorf("work folder of %s kept = %v, want %v", id, err == nil, keep)
				}
				r, err := p.repos.Run.Get(ctx, filesProject, id)
				if err != nil {
					t.Fatal(err)
				}
				want := keep || name == "artifact_ttl"
				if (r != nil) != want {
					t.Errorf("run %s kept = %v, want %v", id, r != nil, want)
				}
				if page, err := p.stats.Metrics.QueryMetrics(ctx, statsstore.MetricQuery{ProjectID: filesProject, RunID: id}); err != nil || (len(page.Points) == 1) != want {
					t.Errorf("metrics of %s = %v, %v; want kept %v", id, page.Points, err, want)
				}
			}
		})
	}
}

// An admin sets the periods, everyone sees them and what they would delete.
func TestRetentionOverHTTP(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Retention: RetentionConfig{RunTTL: 90 * 24 * time.Hour}})
	router := p.Handler(nil)
	seedRun(t, p, "old", run.StatusFailed, 40*24*time.Hour)
	seedRun(t, p, "kept", run.StatusFailed, 41*24*time.Hour)
	seedRun(t, p, "last", run.StatusSuccess, 42*24*time.Hour)
	if err := p.repos.Run.SetKeep(context.Background(), filesProject, "kept", true); err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string, code int, says string) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/"+filesProject+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if rec := serve(router, req); rec.Code != code || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%s %s %s = %d %s; want %d %s", method, path, body, rec.Code, rec.Body, code, says)
		}
	}
	do("GET", "/retention", "", 200, `{"files_days":null,"run_days":null,"installation":{"files_seconds":0,"run_seconds":7776000}}`)
	do("GET", "/retention/preview", "", 200, `{"files":0,"runs":0,"kept":{"keep":0,"in_use":0,"newest":0}}`)
	do("GET", "/retention/preview?files_days=30", "", 200, `{"files":1,"runs":0,"oldest":`)
	do("GET", "/retention/preview?files_days=10&run_days=30", "", 200, `"kept":{"keep":1,"in_use":0,"newest":1}`)
	do("GET", "/retention/preview?files_days=x", "", 400, "files_days must be a number")
	do("GET", "/retention/preview?files_days=31&run_days=30", "", 400, "cannot be kept longer")
	do("PUT", "/retention", `{"files_days":31,"run_days":30}`, 400, "cannot be kept longer")
	do("PUT", "/retention", `{"files_days":-1}`, 400, "between 0")
	do("GET", "/runs/old", "", 200, `"retention":{"run_at":"`)
	do("PUT", "/retention", `{"files_days":30,"run_days":0}`, 200, `"files_days":30,"run_days":0`)
	do("GET", "/runs/old", "", 200, `"retention":{"files_at":"`)
	do("GET", "/runs/kept", "", 200, `"retention":{"held_by":"keep"}`)
	do("GET", "/runs/last", "", 200, `"retention":{"held_by":"newest"}`)
	p.retention.Run(context.Background())
	do("GET", "/retention", "", 200, `"files":1,"runs":0,"failed":false}`)
	do("GET", "/runs/old", "", 200, `"deletion":"files_done","files_deleted_at":"`)
	do("GET", "/runs/kept", "", 200, `"keep":true}`)
}
