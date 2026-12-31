package statsstore

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"
)

type memoryBackend struct {
	mu      sync.Mutex
	fail    bool
	metrics map[string]MetricPoint
}

type queryBarrierBackend struct {
	*memoryBackend
	queryStarted chan struct{}
	releaseQuery chan struct{}
	appendDone   chan struct{}
	queryOnce    sync.Once
	appendOnce   sync.Once
}

func (b *queryBarrierBackend) AppendMetrics(ctx context.Context, points []MetricPoint) error {
	err := b.memoryBackend.AppendMetrics(ctx, points)
	if err == nil {
		b.appendOnce.Do(func() { close(b.appendDone) })
	}
	return err
}

func (b *queryBarrierBackend) QueryMetrics(ctx context.Context, q MetricQuery) (MetricPage, error) {
	page, err := b.memoryBackend.QueryMetrics(ctx, q)
	b.queryOnce.Do(func() { close(b.queryStarted) })
	select {
	case <-b.releaseQuery:
	case <-ctx.Done():
		return MetricPage{}, ctx.Err()
	}
	return page, err
}

func newMemoryBackend() *memoryBackend {
	return &memoryBackend{metrics: map[string]MetricPoint{}}
}
func (b *memoryBackend) AppendMetrics(_ context.Context, points []MetricPoint) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail {
		return errors.New("offline")
	}
	for _, point := range points {
		b.metrics[point.EventID] = point
	}
	return nil
}
func (b *memoryBackend) QueryMetrics(_ context.Context, q MetricQuery) (MetricPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail {
		return MetricPage{}, errors.New("offline")
	}
	points := make([]MetricPoint, 0, len(b.metrics))
	for _, point := range b.metrics {
		if matchMetric(point, q) {
			points = append(points, point)
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i].ID < points[j].ID })
	return metricPageFrom(points, q), nil
}
func (b *memoryBackend) PurgeProjectMetrics(_ context.Context, projectID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, point := range b.metrics {
		if point.ProjectID == projectID {
			delete(b.metrics, id)
		}
	}
	return nil
}

func (b *memoryBackend) PurgeRunMetrics(_ context.Context, projectID string, runIDs []string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, point := range b.metrics {
		if point.ProjectID == projectID && slices.Contains(runIDs, point.RunID) {
			delete(b.metrics, id)
		}
	}
	return nil
}

// Points of a deleted run that still wait for delivery must not come back.
func TestSpooledBackendPurgesPendingPointsOfRuns(t *testing.T) {
	backend := newMemoryBackend()
	backend.fail = true
	spool, err := openDiskSpool(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := newSpooledBackend(backend, spool)
	defer wrapped.close()
	ctx := context.Background()
	point := func(project, run string) MetricPoint {
		return MetricPoint{ProjectID: project, RunID: run, Ts: time.Now().UTC(), Key: "loss", Value: 1}
	}
	if err = wrapped.AppendMetrics(ctx, []MetricPoint{point("a", "gone"), point("a", "kept")}); err != nil {
		t.Fatal(err)
	}
	if err = wrapped.AppendMetrics(ctx, []MetricPoint{point("b", "gone")}); err != nil {
		t.Fatal(err)
	}
	if err = wrapped.PurgeRunMetrics(ctx, "a", []string{"gone", "other"}); err != nil {
		t.Fatal(err)
	}
	records, err := spool.records()
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, record := range records {
		for _, m := range record.record.Metrics {
			left = append(left, m.ProjectID+"/"+m.RunID)
		}
	}
	slices.Sort(left)
	if !slices.Equal(left, []string{"a/kept", "b/gone"}) {
		t.Fatalf("left = %v", left)
	}
}

func TestSpooledBackendPurgesPendingRecords(t *testing.T) {
	backend := newMemoryBackend()
	backend.fail = true
	spool, err := openDiskSpool(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := newSpooledBackend(backend, spool)
	defer wrapped.close()
	ctx := context.Background()
	for _, project := range []string{"project-a", "project-b"} {
		if err = wrapped.AppendMetrics(ctx, []MetricPoint{{ProjectID: project, RunID: "run", Ts: time.Now().UTC(), Key: "loss", Value: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = wrapped.PurgeProjectMetrics(ctx, "project-a"); err != nil {
		t.Fatal(err)
	}
	records, err := spool.records()
	if err != nil || len(records) != 1 || records[0].record.Metrics[0].ProjectID != "project-b" {
		t.Fatalf("after purge: records=%+v err=%v", records, err)
	}
}

func TestSpoolRecoversMergesAndDeduplicates(t *testing.T) {
	dir := t.TempDir()
	backend := newMemoryBackend()
	backend.fail = true
	spool, err := openDiskSpool(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := newSpooledBackend(backend, spool)
	now := time.Now().UTC()
	if err := wrapped.AppendMetrics(context.Background(), []MetricPoint{{ProjectID: "p", RunID: "r", StepName: "s", Ts: now, Key: "queued"}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		health := wrapped.health()
		return health.Degraded && health.PendingBytes > 0
	})
	page, err := wrapped.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: "s"})
	if err != nil || len(page.Points) != 1 || page.Points[0].EventID == "" || page.Points[0].ID == 0 {
		t.Fatalf("merged page=%+v err=%v", page, err)
	}
	// An offline history read can show a queued sample, but consumers must
	// not rank partial results as if the backend had answered.
	if got, err := LatestMetrics(context.Background(), wrapped, MetricQuery{ProjectID: "p", RunID: "r"}); !errors.Is(err, ErrBackendUnavailable) || got != nil {
		t.Fatalf("offline summary=%+v err=%v", got, err)
	}
	eventID := page.Points[0].EventID
	id := page.Points[0].ID
	wrapped.close()
	backend.fail = false
	reopened, err := openDiskSpool(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	replay := newSpooledBackend(backend, reopened)
	defer replay.close()
	replay.signal()
	eventually(t, func() bool { backend.mu.Lock(); defer backend.mu.Unlock(); return len(backend.metrics) == 1 })
	eventually(t, func() bool {
		health := replay.health()
		return !health.Degraded && health.PendingBytes == 0
	})
	page, err = replay.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: "s"})
	if err != nil || len(page.Points) != 1 || page.Points[0].EventID != eventID || page.Points[0].ID != id {
		t.Fatalf("replayed page=%+v err=%v", page, err)
	}
	if err := replay.AppendMetrics(context.Background(), []MetricPoint{{ProjectID: "p", RunID: "r", StepName: "s", Ts: now, Key: "next"}}); err != nil {
		t.Fatal(err)
	}
	next, _ := replay.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: "s"})
	if len(next.Points) != 2 || next.Points[1].ID <= id {
		t.Fatalf("sequence did not survive restart: %+v", next.Points)
	}
}

func TestSpoolFullIsExplicitAndDegraded(t *testing.T) {
	spool, err := openDiskSpool(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	backend := newMemoryBackend()
	backend.fail = true
	wrapped := newSpooledBackend(backend, spool)
	defer wrapped.close()
	err = wrapped.AppendMetrics(context.Background(), []MetricPoint{{ProjectID: "p", RunID: "r", StepName: "s", Ts: time.Now(), Key: "too large"}})
	if !errors.Is(err, ErrSpoolFull) {
		t.Fatalf("error=%v", err)
	}
	health := wrapped.health()
	if !health.Degraded || health.LastError != "statistics spool is full" {
		t.Fatalf("health=%+v", health)
	}
}

func TestQueryDoesNotLoseRecordMovedFromSpoolToBackend(t *testing.T) {
	backend := &queryBarrierBackend{
		memoryBackend: newMemoryBackend(),
		queryStarted:  make(chan struct{}),
		releaseQuery:  make(chan struct{}),
		appendDone:    make(chan struct{}),
	}
	backend.fail = true
	spool, err := openDiskSpool(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := newSpooledBackend(backend, spool)
	defer wrapped.close()
	if err := wrapped.AppendMetrics(context.Background(), []MetricPoint{{ProjectID: "p", RunID: "r", StepName: "s", Ts: time.Now(), Key: "queued"}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return wrapped.health().LastError == "statistics backend unavailable" })
	backend.mu.Lock()
	backend.fail = false
	backend.mu.Unlock()

	result := make(chan MetricPage, 1)
	go func() {
		page, _ := wrapped.QueryMetrics(context.Background(), MetricQuery{ProjectID: "p", RunID: "r", StepName: "s"})
		result <- page
	}()
	<-backend.queryStarted
	wrapped.signal()
	select {
	case <-backend.appendDone:
		// An unlocked query allows delivery to move and acknowledge the record
		// while the query still holds an older backend snapshot.
	case <-time.After(50 * time.Millisecond):
	}
	close(backend.releaseQuery)
	page := <-result
	if len(page.Points) != 1 || page.Points[0].Key != "queued" {
		t.Fatalf("record disappeared during delivery: %+v", page.Points)
	}
}

func TestSuccessfulFlushDoesNotClearNewerError(t *testing.T) {
	b := &spooledBackend{}
	generation := b.errorGeneration()
	b.setError(ErrSpoolFull)
	b.clearErrorIfGeneration(generation)
	b.mu.RLock()
	err := b.lastErr
	b.mu.RUnlock()
	if !errors.Is(err, ErrSpoolFull) {
		t.Fatalf("newer error was cleared by stale success: %v", err)
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met")
}
