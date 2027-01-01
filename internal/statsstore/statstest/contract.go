// Package statstest holds the one test every metric store has to pass, the
// built-in database as well as the external ones.
package statstest

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/statsstore"
)

// Projects are the projects the contract writes for. A store that refers to the
// table of projects needs them there before.
var Projects = []string{"contract-a", "contract-b"}

// slow is above what a store may take for the points of the largest test. The
// server gives a request of its own 15 seconds.
const slow = 8 * time.Second

// Contract checks b, which holds nothing yet.
func Contract(t *testing.T, b statsstore.MetricBackend) {
	c := contract{b}
	t.Run("empty", c.empty)
	t.Run("keeps what is written", c.keeps)
	t.Run("writes a batch once", c.once)
	t.Run("filters", c.filters)
	t.Run("latest", c.latest)
	t.Run("many points", c.many)
	t.Run("deletes", c.deletes)
}

type contract struct{ b statsstore.MetricBackend }

func point(id int64, project, run, step, key string, value float64, ts time.Time) statsstore.MetricPoint {
	return statsstore.MetricPoint{ID: id, EventID: fmt.Sprintf("%s-%s-%d", project, run, id), ProjectID: project, RunID: run, StepName: step, Key: key, Value: value, Ts: ts}
}

func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

func (c contract) write(t *testing.T, points ...statsstore.MetricPoint) {
	t.Helper()
	if err := c.b.AppendMetrics(context.Background(), points); err != nil {
		t.Fatal(err)
	}
}

// read follows the pages to the end. The IDs have to ascend; the built-in
// database gives its own, so they are taken out of what is compared.
func (c contract) read(t *testing.T, q statsstore.MetricQuery) []statsstore.MetricPoint {
	t.Helper()
	all := []statsstore.MetricPoint{}
	var last int64
	for {
		page, err := c.b.QueryMetrics(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if limit := statsstore.NormalizeLimit(q.Limit); len(page.Points) > limit || page.NextCursor != "" && len(page.Points) != limit {
			t.Fatalf("a page has %d points, its limit is %d", len(page.Points), limit)
		}
		for _, p := range page.Points {
			if p.ID <= last {
				t.Fatalf("ID %d comes after %d", p.ID, last)
			}
			last, p.ID, p.Ts = p.ID, 0, p.Ts.UTC()
			all = append(all, p)
		}
		if q.Cursor = page.NextCursor; q.Cursor == "" {
			return all
		}
	}
}

func (c contract) expect(t *testing.T, q statsstore.MetricQuery, want ...statsstore.MetricPoint) {
	t.Helper()
	got := c.read(t, q)
	want = slices.Clone(want)
	for i := range want {
		want[i].ID = 0
	}
	if len(got) != len(want) {
		t.Fatalf("read %d points, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("point %d is\n%+v, want\n%+v", i, got[i], want[i])
		}
	}
}

// gone waits a little, as some stores delete in the background.
func (c contract) gone(t *testing.T, q statsstore.MetricQuery) {
	t.Helper()
	for deadline := time.Now().Add(slow); ; time.Sleep(100 * time.Millisecond) {
		left := len(c.read(t, q))
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d points of %s/%s are left", left, q.ProjectID, q.RunID)
		}
	}
}

// A new installation reads and deletes before anything is written.
func (c contract) empty(t *testing.T) {
	c.expect(t, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "none"})
	if err := c.b.PurgeRunMetrics(context.Background(), Projects[0], []string{"none"}); err != nil {
		t.Error(err)
	}
	if err := c.b.PurgeProjectMetrics(context.Background(), Projects[0]); err != nil {
		t.Error(err)
	}
}

func (c contract) keeps(t *testing.T) {
	at := now()
	var want []statsstore.MetricPoint
	for i, name := range []string{"loss", "val loss", "a,b=c", `a\b`, `a"b'c`, "val/loss", "손실", "$x{y}", "a\tb", "%s", "3f2c-11"} {
		want = append(want, point(int64(i+1), Projects[0], "keeps-1", name, name, .1, at))
	}
	for i, value := range []float64{0, -1, 1e300, -1e-300, 1.0 / 3, 9007199254740993} {
		want = append(want, point(int64(i+100), Projects[0], "keeps-1", "values", "v", value, at))
	}
	for week := range 4 {
		want = append(want, point(int64(150+week), Projects[0], "keeps-1", "weeks", "w", 1, at.AddDate(0, 0, -7*week)))
	}
	want = append(want, point(200, Projects[0], "keeps-1", "clock", "ahead", 1, at.Add(10*time.Minute)))
	c.write(t, want...)
	c.expect(t, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "keeps-1"}, want...)
	for _, p := range want[:11] {
		c.expect(t, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "keeps-1", StepName: p.StepName, Keys: []string{p.Key}}, p)
	}
	// Names are compared whole.
	c.expect(t, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "keeps"})
	c.expect(t, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "keeps-1", Keys: []string{"LOSS", "val"}})
}

// The spool sends a batch again when it did not hear that it arrived.
func (c contract) once(t *testing.T) {
	at := now()
	want := []statsstore.MetricPoint{point(1, Projects[0], "once", "s", "k", 1, at), point(2, Projects[0], "once", "s", "k", 1, at), point(3, Projects[0], "once", "s", "k", 2, at)}
	c.write(t, want...)
	c.write(t, want...)
	c.expect(t, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "once"}, want...)
}

func (c contract) filters(t *testing.T) {
	at := now()
	var all []statsstore.MetricPoint
	for i := range 12 {
		all = append(all, point(int64(i+1), Projects[0], "filters", []string{"train", "eval"}[i%2], []string{"loss", "acc", "lr"}[i%3], float64(i), at.Add(time.Duration(i)*time.Second)))
	}
	other := point(50, Projects[1], "filters", "train", "loss", 50, at)
	c.write(t, append(slices.Clone(all), other)...)
	q := statsstore.MetricQuery{ProjectID: Projects[0], RunID: "filters"}
	pick := func(keep func(i int) bool) (out []statsstore.MetricPoint) {
		for i, p := range all {
			if keep(i) {
				out = append(out, p)
			}
		}
		return out
	}
	c.expect(t, q, all...)
	c.expect(t, statsstore.MetricQuery{ProjectID: Projects[1], RunID: "filters"}, other)
	paged := q
	paged.Limit = 5
	c.expect(t, paged, all...)
	paged.Limit = 6 // the last page is full
	c.expect(t, paged, all...)
	step := q
	step.StepName = "eval"
	c.expect(t, step, pick(func(i int) bool { return i%2 == 1 })...)
	keys := q
	keys.Keys, keys.Limit = []string{"loss", "lr"}, 3
	c.expect(t, keys, pick(func(i int) bool { return i%3 != 1 })...)
	since := q
	since.Since = all[4].Ts
	c.expect(t, since, all[4:]...)
	until := q
	until.Until = all[4].Ts
	c.expect(t, until, all[:5]...)
}

func (c contract) latest(t *testing.T) {
	at := now()
	all := []statsstore.MetricPoint{
		point(1, Projects[0], "latest", "train", "loss", 3, at), point(2, Projects[0], "latest", "eval", "loss", 2, at),
		point(3, Projects[0], "latest", "train", "loss", 1, at), point(4, Projects[0], "latest", "train", "acc", 4, at),
	}
	c.write(t, all...)
	got, err := statsstore.LatestMetrics(context.Background(), c.b, statsstore.MetricQuery{ProjectID: Projects[0], RunID: "latest"})
	if err != nil {
		t.Fatal(err)
	}
	var values []float64
	for _, p := range got {
		values = append(values, p.Value)
	}
	if !slices.Equal(values, []float64{2, 1, 4}) {
		t.Fatalf("latest values %v", values)
	}
}

// Twelve thousand points are a long training run that prints every step.
func (c contract) many(t *testing.T) {
	at := now()
	all := make([]statsstore.MetricPoint, 12000)
	for i := range all { // twenty of one series share a time
		all[i] = point(int64(i+1), Projects[0], "many", "s", "loss", float64(i), at.Add(time.Duration(i/20)*time.Microsecond))
	}
	began := time.Now()
	c.write(t, all...)
	q := statsstore.MetricQuery{ProjectID: Projects[0], RunID: "many", Limit: statsstore.MaxPageLimit}
	c.expect(t, q, all...)
	if err := c.b.PurgeRunMetrics(context.Background(), Projects[0], []string{"many"}); err != nil {
		t.Fatal(err)
	}
	c.gone(t, q)
	if took := time.Since(began); took > slow {
		t.Errorf("writing, reading and deleting took %v", took)
	}
}

func (c contract) deletes(t *testing.T) {
	at := now()
	in := func(project, run string) statsstore.MetricQuery {
		return statsstore.MetricQuery{ProjectID: project, RunID: run}
	}
	kept, other := point(13, Projects[0], "del-3", "s", "k", 3, at), point(14, Projects[1], "del-1", "s", "k", 4, at)
	c.write(t, point(11, Projects[0], "del-1", "s", "k", 1, at), point(12, Projects[0], "del-2", "s", "k", 2, at.Add(10*time.Minute)), kept, other)
	if err := c.b.PurgeRunMetrics(context.Background(), Projects[0], []string{"del-1", "del-2", "none"}); err != nil {
		t.Fatal(err)
	}
	c.gone(t, in(Projects[0], "del-1"))
	c.gone(t, in(Projects[0], "del-2"))
	c.expect(t, in(Projects[0], "del-3"), kept)
	c.expect(t, in(Projects[1], "del-1"), other)
	if err := c.b.PurgeProjectMetrics(context.Background(), Projects[0]); err != nil {
		t.Fatal(err)
	}
	c.gone(t, in(Projects[0], "del-3"))
	c.expect(t, in(Projects[1], "del-1"), other)
}
