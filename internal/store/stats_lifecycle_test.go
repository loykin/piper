package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func TestDeleteRunPreservesLogsAndMetrics(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	const projectID = "stats-lifecycle-project"
	const runID = "run-1"
	if err := repos.Project.Create(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	if err := repos.Run.Create(ctx, &run.Run{ID: runID, ProjectID: projectID, PipelineName: "pipeline", Status: run.StatusSuccess, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := repos.Stats.AppendLogs(ctx, []statsstore.LogLine{{ProjectID: projectID, RunID: runID, StepName: "step", Ts: time.Now().UTC(), Stream: "stdout", Line: "kept"}}); err != nil {
		t.Fatal(err)
	}
	if err := repos.Stats.AppendMetrics(ctx, []statsstore.MetricPoint{{ProjectID: projectID, RunID: runID, StepName: "step", Key: "loss", Value: 0.5, Ts: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}

	if err := repos.DeleteRun(ctx, projectID, runID); err != nil {
		t.Fatal(err)
	}
	if got, err := repos.Run.Get(ctx, projectID, runID); err != nil || got != nil {
		t.Fatalf("run still exists: got=%#v err=%v", got, err)
	}
	logs, err := repos.Stats.QueryLogs(ctx, statsstore.LogQuery{ProjectID: projectID, RunID: runID, StepName: "step"})
	if err != nil || len(logs.Lines) != 1 || logs.Lines[0].Line != "kept" {
		t.Fatalf("logs were not preserved: logs=%#v err=%v", logs, err)
	}
	metrics, err := repos.Stats.QueryMetrics(ctx, statsstore.MetricQuery{ProjectID: projectID, RunID: runID, StepName: "step"})
	if err != nil || len(metrics.Points) != 1 || metrics.Points[0].Key != "loss" {
		t.Fatalf("metrics were not preserved: metrics=%#v err=%v", metrics, err)
	}
}
