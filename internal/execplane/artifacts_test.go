package execplane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
)

// ─── artifact list / download read the request project's keys ───────────────

// A run's artifacts are listed and downloaded from objectkey.Run of the
// request's project. The same run id under another project finds nothing
// (A1), and a missing object is a plain 404: there is no storage-change
// diagnostic (changing storage.url means the old objects are gone).
func TestPiperArtifacts_ListAndDownloadUseTheProjectKey(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	ctx := context.Background()
	key := objectkey.Artifact("proj-a", "run-1", "train", "model") + "/weights.bin"
	if err := p.store.Put(ctx, key, strings.NewReader("w"), -1); err != nil {
		t.Fatal(err)
	}
	a := &piperArtifacts{p: p}

	got, err := a.List(ctx, "proj-a", "run-1")
	if err != nil || len(got) != 1 {
		t.Fatalf("List(proj-a) = %v, %v; want one step", got, err)
	}
	if steps := got[0]; steps.Step != "train" || len(steps.Artifacts) != 1 || steps.Artifacts[0].Name != "model" || steps.Artifacts[0].Files[0].Path != "weights.bin" {
		t.Fatalf("List(proj-a) = %+v", steps)
	}
	if got, err := a.List(ctx, "proj-b", "run-1"); err != nil || len(got) != 0 {
		t.Fatalf("List(proj-b) = %v, %v; want empty", got, err)
	}

	download := func(projectID, rest string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/runs/run-1/artifacts/train/"+rest, nil)
		rec := httptest.NewRecorder()
		a.ServeDownload(rec, req, projectID, "run-1", "train", rest)
		return rec
	}
	if rec := download("proj-a", "model/weights.bin"); rec.Code != http.StatusOK || rec.Body.String() != "w" {
		t.Fatalf("download proj-a = %d %q", rec.Code, rec.Body.String())
	}
	if rec := download("proj-b", "model/weights.bin"); rec.Code != http.StatusNotFound {
		t.Fatalf("download proj-b = %d, want 404", rec.Code)
	}
	if rec := download("proj-a", "model/missing.bin"); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "mismatch") {
		t.Fatalf("download missing = %d %q, want a plain 404", rec.Code, rec.Body.String())
	}
	if rec := download("proj-a", "model/../../x"); rec.Code != http.StatusBadRequest {
		t.Fatalf("download traversal = %d, want 400", rec.Code)
	}
}

// A run id that is not one path-safe name is not found, before a key is
// built.
func TestPiperArtifacts_RejectsUnsafeRunID(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	a := &piperArtifacts{p: p}
	if _, err := a.List(context.Background(), "proj-a", ".."); !errors.Is(err, run.ErrNotFound) {
		t.Fatalf("List(..) = %v, want run.ErrNotFound", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	a.ServeDownload(rec, req, "proj-a", "..", "train", "model/w")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("download with run .. = %d, want 404", rec.Code)
	}
}

// TestRunArtifactsRequireTheProjectsRun: a run's artifacts list and
// download through the Home answer 404 for a run that does not exist in
// the project, including another project's run whose objects exist under
// that project's key.
func TestRunArtifactsRequireTheProjectsRun(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	ctx := context.Background()
	for _, id := range []string{"proj-a", "proj-b"} {
		if err := p.seedProject(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.repos.Run.Create(ctx, &run.Run{ID: "run-1", ProjectID: "proj-a", PipelineName: "p", Status: run.StatusSuccess, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := p.store.Put(ctx, objectkey.Artifact("proj-a", "run-1", "train", "model")+"/w.bin", strings.NewReader("w"), -1); err != nil {
		t.Fatal(err)
	}
	router := p.Handler(nil)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	if rec := get("/api/projects/proj-a/runs/run-1/artifacts"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"step":"train"`) {
		t.Fatalf("list(proj-a) = %d %s", rec.Code, rec.Body.String())
	}
	if rec := get("/api/projects/proj-a/runs/run-1/artifacts/train/model/w.bin"); rec.Code != http.StatusOK || rec.Body.String() != "w" {
		t.Fatalf("download(proj-a) = %d %q", rec.Code, rec.Body.String())
	}
	if err := p.store.Put(ctx, objectkey.Artifact("proj-a", "run-1", "train", "model")+"/sub/w.csv", strings.NewReader("a,b\n1,x\n"), -1); err != nil {
		t.Fatal(err)
	}
	tables := "/api/projects/proj-a/runs/run-1/tables/train/model/"
	if rec := get(tables + "sub/w.csv"); rec.Code != http.StatusOK ||
		rec.Body.String() != `{"path":"train/model/sub/w.csv","columns":[{"name":"a","type":"number"},{"name":"b","type":"text"}],"rows":[[1,"x"]]}` {
		t.Errorf("table = %d %s", rec.Code, rec.Body.String())
	}
	for file, code := range map[string]int{"none.csv": http.StatusNotFound, "w.bin": http.StatusUnprocessableEntity} {
		if rec := get(tables + file); rec.Code != code {
			t.Errorf("table %s = %d %s, want %d", file, rec.Code, rec.Body.String(), code)
		}
	}
	for _, tc := range []struct{ projectID, runID string }{{"proj-b", "run-1"}, {"proj-a", "no-such-run"}} {
		base := "/api/projects/" + tc.projectID + "/runs/" + tc.runID + "/artifacts"
		if rec := get(base); rec.Code != http.StatusNotFound {
			t.Errorf("list(%s, %s) = %d, want 404", tc.projectID, tc.runID, rec.Code)
		}
		if rec := get("/api/projects/" + tc.projectID + "/runs/" + tc.runID + "/tables/train/model/sub/w.csv"); rec.Code != http.StatusNotFound {
			t.Errorf("table(%s, %s) = %d, want 404", tc.projectID, tc.runID, rec.Code)
		}
		if rec := get(base + "/train/model/w.bin"); rec.Code != http.StatusNotFound {
			t.Errorf("download(%s, %s) = %d, want 404", tc.projectID, tc.runID, rec.Code)
		}
	}
}
