package statsstore

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

type stubBackend struct{}

func (stubBackend) AppendMetrics(context.Context, []MetricPoint) error { return nil }
func (stubBackend) QueryMetrics(context.Context, MetricQuery) (MetricPage, error) {
	return MetricPage{}, nil
}
func (stubBackend) PurgeProjectMetrics(context.Context, string) error       { return nil }
func (stubBackend) PurgeRunMetrics(context.Context, string, []string) error { return nil }

type metricPurgeBackend struct{ projects []string }

func (*metricPurgeBackend) AppendMetrics(context.Context, []MetricPoint) error { return nil }
func (*metricPurgeBackend) QueryMetrics(context.Context, MetricQuery) (MetricPage, error) {
	return MetricPage{}, nil
}
func (*metricPurgeBackend) PurgeRunMetrics(context.Context, string, []string) error { return nil }
func (b *metricPurgeBackend) PurgeProjectMetrics(_ context.Context, projectID string) error {
	b.projects = append(b.projects, projectID)
	return nil
}

func TestCursorRoundTripAndValidation(t *testing.T) {
	query := MetricQuery{ProjectID: "p", RunID: "r", StepName: "s"}
	cursor := CursorForMetricQuery(42, query)
	if cursor == "" || cursor == "42" {
		t.Fatalf("cursor is not opaque: %q", cursor)
	}
	id, err := MetricIDFromCursor(cursor, query)
	if err != nil || id != 42 {
		t.Fatalf("round trip = %d, %v", id, err)
	}
	for _, bad := range []string{"not-a-cursor", "42"} {
		if _, err := MetricIDFromCursor(bad, query); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("cursor %q error = %v, want ErrInvalidCursor", bad, err)
		}
	}
}

func TestQueryCursorRejectsFilterReuse(t *testing.T) {
	query := MetricQuery{ProjectID: "p", RunID: "r", StepName: "s", Keys: []string{"loss"}}
	cursor := CursorForMetricQuery(9, query)
	if id, err := MetricIDFromCursor(cursor, query); err != nil || id != 9 {
		t.Fatalf("round trip=%d,%v", id, err)
	}
	changed := query
	changed.Keys = []string{"accuracy"}
	if _, err := MetricIDFromCursor(cursor, changed); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("reused cursor error=%v", err)
	}
}

func TestStoreClosesSharedResourcesOnce(t *testing.T) {
	var calls atomic.Int32
	store := NewStore(nil, Capabilities{}, func() error {
		calls.Add(1)
		return nil
	})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("close calls = %d, want 1", calls.Load())
	}
}

func TestStorePurgeProjectPurgesTheMetrics(t *testing.T) {
	metrics := &metricPurgeBackend{}
	store := NewStore(metrics, Capabilities{}, nil)
	if err := store.PurgeProject(context.Background(), "project-a"); err != nil {
		t.Fatal(err)
	}
	if len(metrics.projects) != 1 || metrics.projects[0] != "project-a" {
		t.Fatalf("metric purges = %v", metrics.projects)
	}
}

func TestOpenUsesFallbackAndGatesExternalURLs(t *testing.T) {
	backend := stubBackend{}
	store, err := Open(Config{}, Fallback{Metrics: backend, Capabilities: Capabilities{MetricsBackend: "sqlite"}})
	if err != nil {
		t.Fatal(err)
	}
	if store.Metrics == nil || store.Capabilities.MetricsBackend != "sqlite" {
		t.Fatalf("store = %+v", store)
	}
	if _, err := Open(Config{Metrics: BackendConfig{URL: "elasticsearch://stats"}}, Fallback{Metrics: backend}); err == nil {
		t.Fatal("external backend was accepted without durable spool")
	}
}
