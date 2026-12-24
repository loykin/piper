package logsink

import (
	"sync"
	"testing"
	"time"
)

type mockStore struct {
	mu      sync.Mutex
	batches []LogBatch
}

func (m *mockStore) AppendLog(batch LogBatch) error {
	m.mu.Lock()
	m.batches = append(m.batches, batch)
	m.mu.Unlock()
	return nil
}

func (m *mockStore) received() []LogBatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]LogBatch, len(m.batches))
	copy(out, m.batches)
	return out
}

func (m *mockStore) totalLines() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, p := range m.batches {
		n += len(p.Lines)
	}
	return n
}

func TestBufferedLogSink_StopFlushesPendingLines(t *testing.T) {
	store := &mockStore{}
	sink := NewBufferedLogSink("proj-1", store)

	now := time.Now()
	sink.Append("run-1", "runtime", "stdout", "line1", now)
	sink.Append("run-1", "runtime", "stdout", "line2", now)
	sink.Stop()

	if got := store.totalLines(); got != 2 {
		t.Fatalf("total lines after Stop = %d, want 2", got)
	}
	for _, p := range store.received() {
		if p.ProjectID != "proj-1" || p.RunID != "run-1" || p.StepName != "runtime" {
			t.Fatalf("unexpected push metadata: %+v", p)
		}
	}
}

func TestBufferedLogSink_FlushesOnTimer(t *testing.T) {
	store := &mockStore{}
	sink := NewBufferedLogSink("proj-2", store)
	defer sink.Stop()

	sink.Append("run-2", "runtime", "stdout", "hello", time.Now())

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if store.totalLines() >= 1 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("line was not flushed within 3s (expected flush timer to fire)")
}

func TestBufferedLogSink_GroupsByRunIDAndStep(t *testing.T) {
	store := &mockStore{}
	sink := NewBufferedLogSink("proj-3", store)

	now := time.Now()
	sink.Append("run-a", "step-1", "stdout", "a1", now)
	sink.Append("run-b", "step-2", "stdout", "b1", now)
	sink.Append("run-a", "step-1", "stdout", "a2", now)
	sink.Stop()

	if store.totalLines() != 3 {
		t.Fatalf("total lines = %d, want 3", store.totalLines())
	}

	counts := map[string]int{}
	for _, p := range store.received() {
		counts[p.RunID] += len(p.Lines)
	}
	if counts["run-a"] != 2 {
		t.Fatalf("run-a lines = %d, want 2", counts["run-a"])
	}
	if counts["run-b"] != 1 {
		t.Fatalf("run-b lines = %d, want 1", counts["run-b"])
	}
}

func TestBufferedLogSink_StopIsIdempotent(t *testing.T) {
	store := &mockStore{}
	sink := NewBufferedLogSink("proj-5", store)
	sink.Append("run-5", "runtime", "stdout", "x", time.Now())
	sink.Stop()
	sink.Stop() // must not panic
}

func TestBufferedLogSink_AppendDoesNotBlockWhenFull(t *testing.T) {
	store := &mockStore{}
	sink := NewBufferedLogSink("proj-4", store)
	defer sink.Stop()

	done := make(chan struct{})
	go func() {
		now := time.Now()
		for i := 0; i < logSinkBufSize*3; i++ {
			sink.Append("run-4", "runtime", "stdout", "x", now)
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Append blocked under full buffer")
	}
}
