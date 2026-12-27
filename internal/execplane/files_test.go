package execplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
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
	if err := p.repos.Serving.Create(context.Background(), &serving.Service{ProjectID: filesProject, Name: name, RunID: runID, Artifact: label, Status: status, YAML: "x", CreatedAt: now, UpdatedAt: now}); err != nil {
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

func labels(entries []FileEntry) string {
	var out []string
	for _, e := range entries {
		label := e.Label
		if e.Unused {
			label = "unused"
		}
		out = append(out, strings.TrimSuffix(e.Path, "/")+"="+label)
	}
	return strings.Join(out, " ")
}

func deletePath(router http.Handler, path string) *httptest.ResponseRecorder {
	return serve(router, httptest.NewRequest(http.MethodDelete, filesPath("/"+path), nil))
}

// The browser lists one level with the names the server knows, folder totals
// and paging, and downloads a file.
func TestFilesListAndDownload(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	if got := listEntries(t, router, ""); len(got) != 0 {
		t.Fatalf("new project = %+v, want no folders", got)
	}
	if got := listEntries(t, router, "?prefix=runs"); len(got) != 0 {
		t.Fatalf("runs of a new project = %+v", got)
	}
	seedRun(t, p, "run-old", run.StatusSuccess, 2*time.Hour)
	seedRun(t, p, "run-new", run.StatusSuccess, time.Hour)
	putFile(t, p, objectkey.Artifact(filesProject, "gone", "s", "a")+"/f")
	createTestUpload(t, router, filesProject, "weights", uploadFilePart{"w.bin", "w"})

	if got := labels(listEntries(t, router, "")); got != "runs= uploads=" {
		t.Fatalf("root = %q", got)
	}
	runs := listEntries(t, router, "?prefix=runs/")
	if got := labels(runs); got != "runs/gone=unused runs/run-new=iris runs/run-old=iris" {
		t.Fatalf("runs = %q", got)
	}
	if runs[1].Size != 8 || runs[1].ModifiedAt.IsZero() {
		t.Fatalf("run folder total = %+v, want 8 bytes and a time", runs[1])
	}
	if got := listEntries(t, router, "?prefix=uploads"); len(got) != 1 || got[0].Label != "weights" {
		t.Fatalf("uploads = %+v", got)
	}
	rec := serve(router, httptest.NewRequest(http.MethodGet, filesPath("?prefix=runs&limit=1&offset=2"), nil))
	if rec.Header().Get("X-Total-Count") != "3" || !strings.Contains(rec.Body.String(), "run-old") || strings.Contains(rec.Body.String(), "run-new") {
		t.Fatalf("page 2 = %s (total %s)", rec.Body.String(), rec.Header().Get("X-Total-Count"))
	}
	rec = serve(router, httptest.NewRequest(http.MethodGet, filesPath("/runs/run-new/train/model/model.json"), nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "data" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	for path, want := range map[string]int{
		"?prefix=runs/none":              http.StatusNotFound,
		"?prefix=runs/../../other":       http.StatusBadRequest,
		"/runs/run-new/train/model/none": http.StatusNotFound,
	} {
		if rec := serve(router, httptest.NewRequest(http.MethodGet, filesPath(path), nil)); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}

// Each owner deletes what nothing uses, down to one file, and refuses the
// rest with a reason.
func TestFilesDelete(t *testing.T) {
	ctx := context.Background()
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	for _, id := range []string{"free", "served", "stopped"} {
		seedRun(t, p, id, run.StatusSuccess, time.Hour)
	}
	seedRun(t, p, "active", run.StatusRunning, time.Hour)
	seedService(t, p, "live", serving.StatusRunning, "served", "train/model")
	seedService(t, p, "off", serving.StatusStopped, "stopped", "train/model")
	putFile(t, p, objectkey.Artifact(filesProject, "gone", "s", "a")+"/f")

	createTestUpload(t, router, filesProject, "used", uploadFilePart{"w.bin", "w"})
	createTestUpload(t, router, filesProject, "idle", uploadFilePart{"w.bin", "w"})
	seedService(t, p, "from-upload", serving.StatusStopped, "", "upload:used")
	uploadID := func(name string) string {
		u, err := p.repos.Upload.GetByName(ctx, filesProject, name)
		if err != nil || u == nil {
			t.Fatalf("upload %s = %+v, %v", name, u, err)
		}
		return u.ID
	}
	used, idle := uploadID("used"), uploadID("idle")
	putFile(t, p, objectkey.Upload(filesProject, "lost")+"w.bin")

	if err := p.repos.PipelineTemplate.Create(ctx, &template.Template{ProjectID: filesProject, ID: "tpl", Name: "iris", Version: 3, YAML: "x", SnapshotID: "snap", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	putFile(t, p, objectkey.Snapshot(filesProject, "snap")+"train.py")
	putFile(t, p, objectkey.Snapshot(filesProject, "left")+"train.py")

	for _, tc := range []struct {
		path string
		code int
		says string
	}{
		{"runs/served", http.StatusConflict, "live"},
		{"runs/served/train/report", http.StatusConflict, "live"},
		{"runs/stopped", http.StatusConflict, "off"},
		{"runs/active", http.StatusConflict, "not ended"},
		{"uploads/" + used, http.StatusConflict, "from-upload"},
		{"uploads/" + idle + "/w.bin", http.StatusConflict, "whole upload"},
		{"snapshots/snap", http.StatusConflict, "iris v3"},
		{"runs", http.StatusBadRequest, ""},
		{"runs/free/train/mod", http.StatusNotFound, ""},
		{"other/x", http.StatusNotFound, ""},
		{"runs/free/train/report/report.html", http.StatusNoContent, ""},
		{"runs/free/", http.StatusNoContent, ""},
		{"runs/gone", http.StatusNoContent, ""},
		{"uploads/" + idle, http.StatusNoContent, ""},
		{"uploads/lost", http.StatusNoContent, ""},
		{"snapshots/left", http.StatusNoContent, ""},
	} {
		if tc.path == "runs/free/" && !stored(t, p, objectkey.Artifact(filesProject, "free", "train", "model")) {
			t.Error("deleting one file took its neighbour with it")
		}
		rec := deletePath(router, tc.path)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("DELETE %s = %d %s, want %d %q", tc.path, rec.Code, rec.Body.String(), tc.code, tc.says)
		}
		if tc.code == http.StatusNoContent && stored(t, p, objectkey.Project(filesProject)+tc.path) {
			t.Errorf("DELETE %s left files", tc.path)
		}
	}
	for _, key := range []string{
		objectkey.Run(filesProject, "served"), objectkey.Run(filesProject, "stopped"), objectkey.Run(filesProject, "active"),
		objectkey.Upload(filesProject, used), objectkey.Snapshot(filesProject, "snap"),
	} {
		if !stored(t, p, key) {
			t.Errorf("%s is in use and was deleted", key)
		}
	}
	if r, err := p.repos.Run.Get(ctx, filesProject, "free"); err != nil || r == nil {
		t.Errorf("the run went with its files: %+v, %v", r, err)
	}
	if u, err := p.repos.Upload.GetByName(ctx, filesProject, "idle"); err != nil || u != nil {
		t.Errorf("the deleted upload's row = %+v, %v", u, err)
	}
}

// Retention keeps a run a service was deployed from, record and files, by
// every rule that deletes runs or artifacts.
func TestRetentionKeepsRunsServicesUse(t *testing.T) {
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
			for id, age := range map[string]time.Duration{"newest": time.Minute, "served": 3 * time.Hour, "stopped": 4 * time.Hour, "old": 5 * time.Hour} {
				seedRun(t, p, id, run.StatusSuccess, age)
				putStepLog(t, p, id, "train", 1, "hello")
			}
			if name == "max_runs" {
				if _, err := p.repos.DB().Exec(`UPDATE runs SET schedule_id='sch'`); err != nil {
					t.Fatal(err)
				}
			}
			seedService(t, p, "live", serving.StatusRunning, "served", "train/model")
			seedService(t, p, "off", serving.StatusStopped, "stopped", "train/model")
			p.runs.CleanupRetention(ctx)
			for id, keep := range map[string]bool{"newest": true, "served": true, "stopped": true, "old": false} {
				if got := stored(t, p, objectkey.Run(filesProject, id)); got != keep {
					t.Errorf("files of %s kept = %v, want %v", id, got, keep)
				}
				if got := stored(t, p, objectkey.StepLog(filesProject, id, "train", 1)); got != keep {
					t.Errorf("log of %s kept = %v, want %v", id, got, keep)
				}
				r, err := p.repos.Run.Get(ctx, filesProject, id)
				if err != nil {
					t.Fatal(err)
				}
				if want := keep || name == "artifact_ttl"; (r != nil) != want {
					t.Errorf("run %s kept = %v, want %v", id, r != nil, want)
				}
			}
		})
	}
}
