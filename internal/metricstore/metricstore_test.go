package metricstore_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/loykin/piper/internal/metricstore"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/storetest"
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

func TestDB_Contract(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: filepath.Join(t.TempDir(), "piper.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	storetest.Metrics(t, repos)
}

func TestDB_EmptyAppend(t *testing.T) {
	ls := openTestStore(t)
	if err := ls.AppendMetrics(context.Background(), nil); err != nil {
		t.Errorf("empty metric append failed: %v", err)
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
