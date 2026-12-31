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
	store, err := Open(Config{}, Fallback{Metrics: backend, Capabilities: Capabilities{TimeRange: true}})
	if err != nil {
		t.Fatal(err)
	}
	if store.Metrics == nil || !store.Capabilities.TimeRange {
		t.Fatalf("store = %+v", store)
	}
	if _, err := Open(Config{Metrics: BackendConfig{URL: "elasticsearch://stats"}}, Fallback{Metrics: backend}); err == nil {
		t.Fatal("external backend was accepted without durable spool")
	}
}

// TestOpenWrapsCredentialResolveFailureDistinctly is a regression test for
// AK: piper.New() needs to tell "the configured credential_ref doesn't
// resolve" apart from other Open failures (bad config shape, a reachable
// backend rejecting the connection) so it can degrade startup only for the
// former. errors.Is against ErrCredentialUnresolved is that signal.
func TestOpenWrapsCredentialResolveFailureDistinctly(t *testing.T) {
	backend := stubBackend{}
	resolveErr := errors.New("credential not found")
	_, err := Open(Config{
		SpoolDir: t.TempDir(),
		Metrics:  BackendConfig{URL: "elasticsearch://stats", CredentialRef: "missing"},
		Resolve:  func(context.Context, string) (map[string]string, error) { return nil, resolveErr },
	}, Fallback{Metrics: backend})
	if err == nil {
		t.Fatal("Open succeeded despite an unresolvable credential_ref")
	}
	if !errors.Is(err, ErrCredentialUnresolved) {
		t.Fatalf("err = %v, want it to wrap ErrCredentialUnresolved", err)
	}
	if !errors.Is(err, resolveErr) {
		t.Fatalf("err = %v, want it to still wrap the original resolve error", err)
	}
}

func TestNewDegradedStoreReportsFailureThroughHealth(t *testing.T) {
	backend := stubBackend{}
	store := NewDegradedStore(Fallback{Metrics: backend, Capabilities: Capabilities{MetricsBackend: "sqlite"}}, "credential not found")
	if store.Metrics == nil {
		t.Fatal("degraded store must still serve from the fallback backend")
	}
	health := store.Health()
	if health.Healthy {
		t.Fatal("Health().Healthy = true, want false")
	}
	if !health.Degraded || health.LastError != "credential not found" {
		t.Fatalf("Health() = %+v, want Degraded=true and the given LastError", health)
	}
}
