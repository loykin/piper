package logstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/logstore"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func openTestStore(t *testing.T) *logstore.DB {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	// logs/run_metrics FK-reference projects(id); every test below logs
	// against "project-a", which must exist.
	if err := repos.Project.Create(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	return repos.Stats
}

func queryLines(t *testing.T, ls *logstore.DB, runID, step string) []statsstore.LogLine {
	t.Helper()
	page, err := ls.QueryLogs(context.Background(), statsstore.LogQuery{ProjectID: "project-a", RunID: runID, StepName: step})
	if err != nil {
		t.Fatal(err)
	}
	return page.Lines
}

func queryPoints(t *testing.T, ls *logstore.DB, runID, step string) []statsstore.MetricPoint {
	t.Helper()
	page, err := ls.QueryMetrics(context.Background(), statsstore.MetricQuery{ProjectID: "project-a", RunID: runID, StepName: step})
	if err != nil {
		t.Fatal(err)
	}
	return page.Points
}

func TestDB_AppendAndQueryLogs(t *testing.T) {
	ls := openTestStore(t)
	if err := ls.AppendLogs(context.Background(), []statsstore.LogLine{
		{ProjectID: "project-a", RunID: "r1", StepName: "train", Ts: time.Now(), Stream: "stdout", Line: "epoch 1"},
		{ProjectID: "project-a", RunID: "r1", StepName: "train", Ts: time.Now(), Stream: "stdout", Line: "epoch 2"},
		{ProjectID: "project-a", RunID: "r1", StepName: "eval", Ts: time.Now(), Stream: "stdout", Line: "other step"},
	}); err != nil {
		t.Fatal(err)
	}
	got := queryLines(t, ls, "r1", "train")
	if len(got) != 2 || got[0].Line != "epoch 1" || got[1].Line != "epoch 2" {
		t.Fatalf("lines = %+v", got)
	}
	if got[0].EventID == "" {
		t.Fatal("a line appended without an event ID was not given one")
	}
}

func TestDB_QueryLogsIsBoundedAndTimeFiltered(t *testing.T) {
	ls := openTestStore(t)
	base := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 4; i++ {
		if err := ls.AppendLogs(context.Background(), []statsstore.LogLine{{ProjectID: "project-a", RunID: "r1", StepName: "s1", Ts: base.Add(time.Duration(i) * time.Minute), Stream: "stdout", Line: "line"}}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := ls.QueryLogs(context.Background(), statsstore.LogQuery{ProjectID: "project-a", RunID: "r1", StepName: "s1", Since: base.Add(time.Minute), Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Lines) != 2 || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	second, err := ls.QueryLogs(context.Background(), statsstore.LogQuery{ProjectID: "project-a", RunID: "r1", StepName: "s1", Cursor: first.NextCursor, Since: base.Add(time.Minute), Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Lines) != 1 || second.NextCursor != "" || second.Lines[0].ID <= first.Lines[1].ID {
		t.Fatalf("second page = %+v", second)
	}
}

func TestDB_EmptyAppend(t *testing.T) {
	ls := openTestStore(t)
	if err := ls.AppendLogs(context.Background(), nil); err != nil {
		t.Errorf("empty append failed: %v", err)
	}
	if err := ls.AppendMetrics(context.Background(), nil); err != nil {
		t.Errorf("empty metric append failed: %v", err)
	}
}

func TestDB_EventIDsDeduplicateRetries(t *testing.T) {
	ls := openTestStore(t)
	line := statsstore.LogLine{EventID: "log-1", ProjectID: "project-a", RunID: "r1", StepName: "s1", Ts: time.Now(), Stream: "stdout", Line: "once"}
	for i := 0; i < 2; i++ {
		if err := ls.AppendLogs(context.Background(), []statsstore.LogLine{line}); err != nil {
			t.Fatal(err)
		}
	}
	if got := queryLines(t, ls, "r1", "s1"); len(got) != 1 || got[0].EventID != "log-1" {
		t.Fatalf("deduplicated logs = %#v", got)
	}

	metric := statsstore.MetricPoint{EventID: "metric-1", ProjectID: "project-a", RunID: "r1", StepName: "s1", Key: "loss", Value: 1, Ts: time.Now()}
	for i := 0; i < 2; i++ {
		if err := ls.AppendMetrics(context.Background(), []statsstore.MetricPoint{metric}); err != nil {
			t.Fatal(err)
		}
	}
	if got := queryPoints(t, ls, "r1", "s1"); len(got) != 1 || got[0].EventID != "metric-1" {
		t.Fatalf("deduplicated metrics = %#v", got)
	}
}

func TestDB_QueryMetricsFiltersKeysAndPaginates(t *testing.T) {
	ls := openTestStore(t)
	base := time.Now().UTC().Add(-time.Hour)
	for i, key := range []string{"loss", "accuracy", "loss"} {
		metric := statsstore.MetricPoint{ProjectID: "project-a", RunID: "r1", StepName: "train", Key: key, Value: float64(i), Ts: base.Add(time.Duration(i) * time.Minute)}
		if err := ls.AppendMetrics(context.Background(), []statsstore.MetricPoint{metric}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := ls.QueryMetrics(context.Background(), statsstore.MetricQuery{ProjectID: "project-a", RunID: "r1", StepName: "train", Keys: []string{"loss"}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Points) != 1 || first.Points[0].Key != "loss" || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	second, err := ls.QueryMetrics(context.Background(), statsstore.MetricQuery{ProjectID: "project-a", RunID: "r1", StepName: "train", Keys: []string{"loss"}, Cursor: first.NextCursor, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Points) != 1 || second.Points[0].ID <= first.Points[0].ID || second.NextCursor != "" {
		t.Fatalf("second page = %+v", second)
	}
}

func TestDB_PurgeProjectSeparatesStatsKinds(t *testing.T) {
	ls := openTestStore(t)
	ctx := context.Background()
	if err := ls.AppendLogs(ctx, []statsstore.LogLine{{ProjectID: "project-a", RunID: "r1", StepName: "s1", Ts: time.Now(), Stream: "stdout", Line: "log"}}); err != nil {
		t.Fatal(err)
	}
	if err := ls.AppendMetrics(ctx, []statsstore.MetricPoint{{ProjectID: "project-a", RunID: "r1", StepName: "s1", Key: "loss", Value: 1, Ts: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := ls.PurgeProjectLogs(ctx, "project-a"); err != nil {
		t.Fatal(err)
	}
	if logs, metrics := queryLines(t, ls, "r1", "s1"), queryPoints(t, ls, "r1", "s1"); len(logs) != 0 || len(metrics) != 1 {
		t.Fatalf("after log purge: logs=%+v metrics=%+v", logs, metrics)
	}
	if err := ls.PurgeProjectMetrics(ctx, "project-a"); err != nil {
		t.Fatal(err)
	}
	if metrics := queryPoints(t, ls, "r1", "s1"); len(metrics) != 0 {
		t.Fatalf("after metric purge: metrics=%+v", metrics)
	}
}

func TestDB_SweepRetentionIsTimestampBasedAndBounded(t *testing.T) {
	ls := openTestStore(t)
	old := time.Now().UTC().Add(-48 * time.Hour)
	recent := time.Now().UTC()
	if err := ls.AppendLogs(context.Background(), []statsstore.LogLine{
		{ProjectID: "project-a", RunID: "deleted-run", StepName: "s1", Ts: old, Stream: "stdout", Line: "old-1"},
		{ProjectID: "project-a", RunID: "deleted-run", StepName: "s1", Ts: old.Add(time.Second), Stream: "stdout", Line: "old-2"},
		{ProjectID: "project-a", RunID: "live-run", StepName: "s1", Ts: recent, Stream: "stdout", Line: "recent"},
	}); err != nil {
		t.Fatal(err)
	}
	deleted, err := ls.SweepLogs(context.Background(), time.Now().UTC().Add(-24*time.Hour), 1)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	if remaining := queryLines(t, ls, "deleted-run", "s1"); len(remaining) != 1 || remaining[0].Line != "old-2" {
		t.Fatalf("unexpected remaining old logs: %#v", remaining)
	}
	if recentRows := queryLines(t, ls, "live-run", "s1"); len(recentRows) != 1 {
		t.Fatalf("recent logs changed: rows=%#v", recentRows)
	}
}
