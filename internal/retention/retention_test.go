package retention

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/settings"
)

func TestPurge(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	for ttl, want := range map[time.Duration]time.Time{
		-time.Second:   {},
		0:              {},
		24 * time.Hour: now.Add(-24 * time.Hour),
	} {
		var cutoff time.Time
		left := []int64{2, 1, 0} // in parts
		job := Purge("x", ttl, func(_ context.Context, c time.Time) (int64, error) {
			cutoff = c
			n := left[0]
			left = left[1:]
			return n, nil
		})
		deleted, err := job.Run(t.Context(), now)
		if err != nil || !cutoff.Equal(want) || (deleted["x"] == 3) != (ttl > 0) {
			t.Errorf("ttl %v: cutoff %v, deleted %v, %v; want cutoff %v", ttl, cutoff, deleted, err, want)
		}
	}
}

func TestRunnerKeepsWhatEachJobDid(t *testing.T) {
	boom := errors.New("boom")
	var order []string
	job := func(name string, n int64, err error) Job {
		return Step(name, func(context.Context) (int64, error) {
			order = append(order, name)
			return n, err
		})
	}
	r := NewRunner(job("a", 1, nil), job("b", 2, boom), job("c", 0, nil))
	if got := r.Last(); len(got) != 0 {
		t.Fatalf("before the first pass: %v", got)
	}
	r.Run(t.Context())
	if !slices.Equal(order, []string{"a", "b", "c"}) {
		t.Fatalf("order = %v", order)
	}
	last := r.Last()
	if len(last) != 3 || last[0].Deleted["a"] != 1 || last[0].Err != nil {
		t.Fatalf("last = %+v", last)
	}
	// What was deleted before the failure is told as well.
	if b := last[1]; b.Job != "b" || b.Deleted["b"] != 2 || !errors.Is(b.Err, boom) || b.At.IsZero() {
		t.Fatalf("b = %+v", b)
	}
}

// A pass that could delete nothing is not told as one with nothing to delete.
func TestDescribeTellsAFailedPass(t *testing.T) {
	for want, err := range map[string]error{"Nothing was due": nil, "Nothing, because the pass failed": errors.New("boom")} {
		r := NewRunner(Step("a", func(context.Context) (int64, error) { return 0, err }))
		r.Run(t.Context())
		items, health := r.Describe()
		if got := string(items[1].Value); got != want || (health.State == settings.Healthy) != (err == nil) {
			t.Errorf("%v: %q, %+v; want %q", err, got, health, want)
		}
	}
}
