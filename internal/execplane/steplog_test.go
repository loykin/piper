package execplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/workloadlog"
)

var stepLogTime = time.Date(2026, 5, 29, 10, 0, 0, 0, time.UTC)

// stepLogFile is a log file with the given lines, one second apart.
func stepLogFile(lines ...string) string {
	var out strings.Builder
	for i, text := range lines {
		out.WriteString(workloadlog.Format(workloadlog.Line{Ts: stepLogTime.Add(time.Duration(i) * time.Second), Stream: workloadlog.StreamStdout, Text: text}) + "\n")
	}
	return out.String()
}

func putStepLog(t *testing.T, p *App, runID, step string, attempt int, lines ...string) string {
	t.Helper()
	key, file := objectkey.StepLog(filesProject, runID, step, attempt), stepLogFile(lines...)
	if err := p.store.Put(context.Background(), key, strings.NewReader(file), int64(len(file))); err != nil {
		t.Fatal(err)
	}
	return key
}

func seedStep(t *testing.T, p *App, runID, step, status string, attempts int) {
	t.Helper()
	if err := p.repos.Step.Upsert(context.Background(), &run.Step{ProjectID: filesProject, RunID: runID, StepName: step, Status: status, Attempts: attempts}); err != nil {
		t.Fatal(err)
	}
}

// A step's log is the stored file of its current attempt, and without one the
// runtime's: here the agent's file, of a step this process never started.
func TestStepLogIsTheStoredFileElseTheRuntimes(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	seedRun(t, p, "r1", run.StatusSuccess, time.Hour)
	seedStep(t, p, "r1", "train", run.StepDone, 2)
	putStepLog(t, p, "r1", "train", 1, "first attempt")
	putStepLog(t, p, "r1", "train", 2, "second attempt")
	seedStep(t, p, "r1", "eval", run.StepFailed, 1)
	live := objectkey.LocalPath(objectkey.WorkRoot(p.cfg.OutputDir), objectkey.StepLog(filesProject, "r1", "eval", 1))
	if err := os.MkdirAll(filepath.Dir(live), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte(stepLogFile("not stored")), 0o600); err != nil {
		t.Fatal(err)
	}
	for step, want := range map[string]string{"train": "second attempt", "eval": "not stored"} {
		path := "/api/projects/" + filesProject + "/runs/r1/steps/" + step + "/logs"
		if rec := serve(router, httptest.NewRequest(http.MethodGet, path, nil)); rec.Code != http.StatusOK || rec.Body.String() != want+"\n" {
			t.Errorf("GET %s = %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
		rec := serve(router, httptest.NewRequest(http.MethodGet, path+"/stream", nil))
		if body := rec.Body.String(); strings.Count(body, want) != 1 || !strings.Contains(body, `"ts":"2026-05-29T10:00:00Z"`) || !strings.Contains(body, "event: done") {
			t.Errorf("GET %s/stream = %s", path, body)
		}
	}
}

// A stored log is a file of the run: the Files page shows it, the artifact list
// does not.
func TestStoredStepLogIsAFileOfTheRun(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	router := p.Handler(nil)
	seedRun(t, p, "r1", run.StatusSuccess, time.Hour)
	putStepLog(t, p, "r1", "train", 1, "hello")

	if got := paths(listEntries(t, router, "?prefix=runs/r1/r1/")); !strings.Contains(got, "runs/r1/r1/train.1.log") {
		t.Errorf("files = %s", got)
	}
	artifacts, err := (&piperArtifacts{p: p}).List(context.Background(), filesProject, "r1")
	if err != nil || len(artifacts) != 1 || artifacts[0].Step != "train" || len(artifacts[0].Artifacts) != 2 {
		t.Errorf("artifacts = %+v, %v; want the two of train", artifacts, err)
	}
}

// The metric lines of a step's stored log become metrics when its result is
// applied, at the times they were printed.
func TestMetricsComeFromTheStoredLog(t *testing.T) {
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	seedRun(t, p, "r1", run.StatusRunning, time.Minute)
	putStepLog(t, p, "r1", "train", 1, "PIPER_METRIC loss=9")
	putStepLog(t, p, "r1", "train", 2, "epoch 1", "PIPER_METRIC loss=0.312", "PIPER_METRIC broken",
		"PIPER_METRIC loss=NaN", "PIPER_METRIC loss=inf", "PIPER_METRIC loss=-Infinity")
	events, unsubscribe := p.events.Subscribe()
	defer unsubscribe()

	persistLogMetrics(context.Background(), p.store, p.stats, p.events,
		proto.TaskResult{ProjectID: filesProject, TaskID: "r1:train", Attempt: 2, Status: proto.TaskStatusFailed})
	select {
	case got := <-events:
		if got.Type != "metric.recorded" || got.ProjectID != filesProject || got.Fields["key"] != "loss" || got.Fields["value"] != 0.312 {
			t.Fatalf("metric event = %#v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("metric.recorded was not published")
	}
	rec := serve(p.Handler(nil), httptest.NewRequest(http.MethodGet, "/api/projects/"+filesProject+"/runs/r1/metrics?step=train", nil))
	var metrics []statsstore.MetricPoint
	if err := json.Unmarshal(rec.Body.Bytes(), &metrics); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("metrics = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	if len(metrics) != 1 || metrics[0].Value != 0.312 || !metrics[0].Ts.Equal(stepLogTime.Add(time.Second)) {
		t.Fatalf("metrics = %+v, want loss=0.312 at the line's time", metrics)
	}
	// A step without a stored log has none.
	persistLogMetrics(context.Background(), p.store, p.stats, p.events, proto.TaskResult{ProjectID: filesProject, TaskID: "r1:eval", Attempt: 1})
}
