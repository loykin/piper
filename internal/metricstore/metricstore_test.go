package metricstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/metricstore"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func openTestStore(t *testing.T) *metricstore.DB {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	// run_metrics references projects(id); every test below writes for
	// "project-a", which must exist.
	if err := repos.Project.Create(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	return repos.Stats
}

func queryPoints(t *testing.T, ls *metricstore.DB, runID, step string) []statsstore.MetricPoint {
	t.Helper()
	page, err := ls.QueryMetrics(context.Background(), statsstore.MetricQuery{ProjectID: "project-a", RunID: runID, StepName: step})
	if err != nil {
		t.Fatal(err)
	}
	return page.Points
}

func TestDB_EmptyAppend(t *testing.T) {
	ls := openTestStore(t)
	if err := ls.AppendMetrics(context.Background(), nil); err != nil {
		t.Errorf("empty metric append failed: %v", err)
	}
}

func TestDB_EventIDsDeduplicateRetries(t *testing.T) {
	ls := openTestStore(t)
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

func TestDB_PurgeProject(t *testing.T) {
	ls := openTestStore(t)
	ctx := context.Background()
	if err := ls.AppendMetrics(ctx, []statsstore.MetricPoint{{ProjectID: "project-a", RunID: "r1", StepName: "s1", Key: "loss", Value: 1, Ts: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := ls.PurgeProjectMetrics(ctx, "project-a"); err != nil {
		t.Fatal(err)
	}
	if metrics := queryPoints(t, ls, "r1", "s1"); len(metrics) != 0 {
		t.Fatalf("after purge: metrics=%+v", metrics)
	}
}

func TestDB_PurgeRuns(t *testing.T) {
	ls := openTestStore(t)
	ctx := context.Background()
	for _, run := range []string{"r1", "r2", "r3"} {
		if err := ls.AppendMetrics(ctx, []statsstore.MetricPoint{{ProjectID: "project-a", RunID: run, StepName: "s1", Key: "loss", Value: 1, Ts: time.Now()}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, purge := range []struct {
		project string
		left    [3]int
	}{{"project-b", [3]int{1, 1, 1}}, {"project-a", [3]int{0, 1, 0}}} {
		if err := ls.PurgeRunMetrics(ctx, purge.project, []string{"r1", "r3", "none"}); err != nil {
			t.Fatal(err)
		}
		for i, run := range []string{"r1", "r2", "r3"} {
			if got := len(queryPoints(t, ls, run, "s1")); got != purge.left[i] {
				t.Errorf("after %s: %s has %d metrics, want %d", purge.project, run, got, purge.left[i])
			}
		}
	}
}

func TestDB_SweepRetentionIsTimestampBasedAndBounded(t *testing.T) {
	ls := openTestStore(t)
	recent := time.Now().UTC()
	old := recent.Add(-48 * time.Hour)
	if err := ls.AppendMetrics(context.Background(), []statsstore.MetricPoint{
		{ProjectID: "project-a", RunID: "deleted-run", StepName: "s1", Ts: old, Key: "old-1"},
		{ProjectID: "project-a", RunID: "deleted-run", StepName: "s1", Ts: old.Add(time.Second), Key: "old-2"},
		{ProjectID: "project-a", RunID: "live-run", StepName: "s1", Ts: recent, Key: "recent"},
	}); err != nil {
		t.Fatal(err)
	}
	deleted, err := ls.SweepMetrics(context.Background(), recent.Add(-24*time.Hour), 1)
	if err != nil || deleted != 1 {
		t.Fatalf("deleted = %d, %v, want 1", deleted, err)
	}
	if remaining := queryPoints(t, ls, "deleted-run", "s1"); len(remaining) != 1 || remaining[0].Key != "old-2" {
		t.Fatalf("unexpected remaining old metrics: %#v", remaining)
	}
	if rows := queryPoints(t, ls, "live-run", "s1"); len(rows) != 1 {
		t.Fatalf("recent metrics changed: %#v", rows)
	}
}
