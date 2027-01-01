package statsstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// flakyBackend fails as a store does: before it writes, after half of a batch, or
// after all of it, when only the answer is lost.
type flakyBackend struct {
	*memoryBackend
	mode byte
}

func (b *flakyBackend) AppendMetrics(ctx context.Context, points []MetricPoint) error {
	switch b.mode {
	case 1:
		return errors.New("refused")
	case 2:
		_ = b.memoryBackend.AppendMetrics(ctx, points[:len(points)/2])
		return errors.New("connection lost")
	case 3:
		_ = b.memoryBackend.AppendMetrics(ctx, points)
		return errors.New("no answer")
	}
	return b.memoryBackend.AppendMetrics(ctx, points)
}

// FuzzSpoolLosesNothing writes metrics while the store fails in every way and the
// server dies and starts again, in any order. Every metric that was taken is in
// the store once at the end, with its value and an id of its own.
//
//	go test ./internal/statsstore -run '^$' -fuzz FuzzSpoolLosesNothing -fuzztime 1m
func FuzzSpoolLosesNothing(f *testing.F) {
	f.Add([]byte{3, 9, 2, 4, 6, 0, 17, 1, 5, 9, 6, 4})
	f.Add([]byte{9, 1, 9, 4, 5, 9, 3, 4, 6, 9, 0, 4})
	f.Fuzz(func(t *testing.T, steps []byte) {
		if len(steps) > 24 {
			return
		}
		ctx, dir := context.Background(), t.TempDir()
		backend := &flakyBackend{memoryBackend: newMemoryBackend()}
		start := func() *spooledBackend {
			spool, err := openDiskSpool(dir, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			// Without the loop, so that the steps say when it sends.
			return &spooledBackend{metrics: backend, spool: spool, ctx: ctx, wake: make(chan struct{}, 1)}
		}
		b, taken := start(), 0
		for _, step := range steps {
			switch {
			case step < 4:
				backend.mode = step
			case step == 4:
				waiting := b.health().PendingBytes > 0
				if err := b.flush(); (err != nil) != (waiting && backend.mode != 0) {
					t.Fatalf("sending in mode %d: %v", backend.mode, err)
				}
			case step == 5: // dies while it writes a file
				if err := os.WriteFile(filepath.Join(dir, ".half"+spoolSuffix+".tmp"), []byte(`{"metr`), 0o600); err != nil {
					t.Fatal(err)
				}
				b = start()
			case step == 6:
				b = start()
			default:
				points := make([]MetricPoint, step%7+1)
				for i := range points {
					points[i] = MetricPoint{ProjectID: "p", RunID: "r", StepName: "s", Key: "k", Value: float64(taken + i), Ts: time.Unix(0, int64(taken+i)).UTC()}
				}
				if err := b.AppendMetrics(ctx, points); err != nil {
					t.Fatal(err)
				}
				taken += len(points)
			}
			// What was taken can be read at once, sent or not.
			page, err := b.QueryMetrics(ctx, MetricQuery{ProjectID: "p", RunID: "r", Limit: 1000})
			if err != nil || len(page.Points) != taken {
				t.Fatalf("read %d of %d metrics: %v", len(page.Points), taken, err)
			}
		}
		backend.mode = 0
		b = start()
		if err := b.flush(); err != nil {
			t.Fatal(err)
		}
		if h := b.health(); h.PendingBytes != 0 {
			t.Fatalf("%d bytes still wait", h.PendingBytes)
		}
		values, ids := map[float64]bool{}, map[int64]bool{}
		for _, p := range backend.metrics {
			values[p.Value], ids[p.ID] = true, true
		}
		if len(backend.metrics) != taken || len(values) != taken || len(ids) != taken {
			t.Fatalf("took %d metrics; the store has %d, with %d values and %d ids", taken, len(backend.metrics), len(values), len(ids))
		}
	})
}
