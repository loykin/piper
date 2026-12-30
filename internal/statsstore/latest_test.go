package statsstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestLatestMetricsAcrossBackendAndSpool(t *testing.T) {
	backend := newMemoryBackend()
	spool, err := openDiskSpool(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	// Keep pending records in the spool for the entire read.
	wrapped := &spooledBackend{metrics: backend, spool: spool}
	point := func(id int, step string, v float64) MetricPoint {
		return MetricPoint{ProjectID: "p", RunID: "r", StepName: step, Key: "score", Value: v, ID: int64(id), EventID: fmt.Sprint(id)}
	}
	for id := 1; id <= MaxPageLimit; id++ {
		p := point(id, "train", 99)
		backend.metrics[p.EventID] = p
	}
	last := point(MaxPageLimit+1, "train", 0)
	backend.metrics[last.EventID] = last
	early := point(1, "train", 99)
	if _, err := spool.put(spoolRecord{Metrics: []MetricPoint{early}}); err != nil {
		t.Fatal(err)
	}
	q := MetricQuery{ProjectID: "p", RunID: "r"}
	got, err := LatestMetrics(context.Background(), wrapped, q)
	if err != nil || len(got) != 1 || got[0].ID != last.ID || got[0].Value != 0 {
		t.Fatalf("expected last observation after a full page, got %v, %v", got, err)
	}

	pending := point(MaxPageLimit+2, "eval", 75)
	other := point(MaxPageLimit+3, "train", 88)
	other.ProjectID = "another"
	if _, err := spool.put(spoolRecord{Metrics: []MetricPoint{pending, other}}); err != nil {
		t.Fatal(err)
	}
	got, err = LatestMetrics(context.Background(), wrapped, q)
	if err != nil || len(got) != 2 || got[0].ID != last.ID || got[1].ID != pending.ID {
		t.Fatalf("expected train and eval in record order, got %v, %v", got, err)
	}
	q.StepName, q.Keys = "eval", []string{"score"}
	got, err = LatestMetrics(context.Background(), wrapped, q)
	if err != nil || len(got) != 1 || got[0].ID != pending.ID {
		t.Fatalf("filtered summary = %v, %v", got, err)
	}
}

type interruptedHistory struct{ stubBackend }

func (interruptedHistory) QueryMetrics(_ context.Context, q MetricQuery) (MetricPage, error) {
	if q.Cursor != "" {
		return MetricPage{}, ErrBackendUnavailable
	}
	return MetricPage{Points: []MetricPoint{{ID: 1, Key: "loss", Value: 99}}, NextCursor: CursorForMetricQuery(1, q)}, nil
}

func TestLatestMetricsRejectsIncompleteHistory(t *testing.T) {
	got, err := LatestMetrics(context.Background(), interruptedHistory{}, MetricQuery{ProjectID: "p", RunID: "r"})
	if !errors.Is(err, ErrBackendUnavailable) || got != nil {
		t.Fatalf("expected failed read, got %v, %v", got, err)
	}
}
