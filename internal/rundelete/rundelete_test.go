package rundelete

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
)

var now = time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)

// world is a project's runs, newest first, and what happened to them. fail
// names the calls that fail, such as "DeleteRun p r1".
type world struct {
	runs      map[string][]*run.Run
	held      map[string]bool
	schedules []*schedule.Schedule
	fail      map[string]bool
	calls     []string
}

func (w *world) call(parts ...string) error {
	c := strings.Join(parts, " ")
	w.calls = append(w.calls, c)
	if w.fail[c] {
		return fmt.Errorf("%s failed", c)
	}
	return nil
}

type projects struct{ w *world }

func (p projects) List(context.Context) ([]*project.ExecutionProject, error) {
	return []*project.ExecutionProject{{ID: "p"}, {ID: "q"}}, nil
}
func (w *world) ListWithMaxRuns(context.Context) ([]*schedule.Schedule, error) {
	return w.schedules, nil
}
func (w *world) List(_ context.Context, projectID string, f run.RunFilter) (listing.Page[*run.Run], error) {
	return listing.All(w.runs[projectID]), nil
}
func (w *world) ListTerminalBefore(_ context.Context, projectID string, cutoff time.Time) ([]*run.Run, error) {
	var out []*run.Run
	for _, r := range w.runs[projectID] {
		if r.EndedAt != nil && r.EndedAt.Before(cutoff) {
			out = append(out, r)
		}
	}
	return out, nil
}
func (w *world) HeldRuns(_ context.Context, projectID string) (map[string]bool, error) {
	if w.fail["HeldRuns "+projectID] {
		return nil, errors.New("no answer")
	}
	return w.held, nil
}

type records struct{ *world }

func (r records) DeleteRun(_ context.Context, p, id string) error { return r.call("row", p, id) }

type files struct{ *world }

func (f files) DeleteRun(_ context.Context, p, id string) error { return f.call("all", p, id) }
func (f files) Delete(_ context.Context, key string) (bool, error) {
	return true, f.call("stored", key[strings.LastIndex(strings.TrimSuffix(key, "/"), "/")+1:len(key)-1])
}

func ended(id string, daysAgo int) *run.Run {
	at := now.AddDate(0, 0, -daysAgo)
	return &run.Run{ID: id, Status: run.StatusSuccess, EndedAt: &at}
}

func (w *world) deleter(p Periods) *Deleter {
	return New(Deps{Projects: projects{w}, Schedules: w, Runs: w, Records: records{w}, Files: files{w}, Periods: p})
}

const day = 24 * time.Hour

func TestPeriods(t *testing.T) {
	for name, tc := range map[string]struct {
		periods Periods
		want    []string
	}{
		"off":   {Periods{}, nil},
		"runs":  {Periods{Runs: 30 * day}, []string{"row p old", "all p old"}},
		"files": {Periods{Files: 7 * day}, []string{"stored mid", "stored old"}},
		"both":  {Periods{Runs: 30 * day, Files: 7 * day}, []string{"row p old", "all p old", "stored mid"}},
	} {
		w := &world{
			runs: map[string][]*run.Run{"p": {{ID: "going", Status: run.StatusRunning}, ended("new", 1), ended("mid", 10), ended("held", 50), ended("old", 50)}},
			held: map[string]bool{"held": true},
		}
		if _, err := w.deleter(tc.periods).Run(t.Context(), now); err != nil || !slices.Equal(w.calls, tc.want) {
			t.Errorf("%s: %v, %v; want %v", name, w.calls, err, tc.want)
		}
	}
}

func TestMaxRuns(t *testing.T) {
	w := &world{
		runs:      map[string][]*run.Run{"p": {{ID: "going", Status: run.StatusRunning}, ended("a", 1), ended("b", 2), ended("held", 3), ended("c", 4)}},
		held:      map[string]bool{"held": true},
		schedules: []*schedule.Schedule{{ID: "s", ProjectID: "p", MaxRuns: 2}},
	}
	done, err := w.deleter(Periods{}).Run(t.Context(), now)
	if err != nil || !slices.Equal(w.calls, []string{"row p c", "all p c"}) || done["runs"] != 1 {
		t.Fatalf("%v, %v, %v", w.calls, done, err)
	}
}

// One failure stops neither the other runs nor the other project, is told, and
// is not counted as deleted.
func TestAFailureDoesNotStopTheRest(t *testing.T) {
	w := &world{
		runs: map[string][]*run.Run{"p": {ended("a", 50), ended("b", 50), ended("c", 50)}, "q": {ended("d", 50)}},
		fail: map[string]bool{"row p a": true, "all p b": true},
	}
	done, err := w.deleter(Periods{Runs: 30 * day}).Run(t.Context(), now)
	want := []string{"row p a", "row p b", "all p b", "row p c", "all p c", "row q d", "all q d"}
	if !slices.Equal(w.calls, want) || done["runs"] != 3 {
		t.Fatalf("%v, %v; want %v", w.calls, done, want)
	}
	if err == nil || !strings.Contains(err.Error(), "row p a failed") || !strings.Contains(err.Error(), "all p b failed") {
		t.Fatalf("err = %v", err)
	}
}

// Who uses a run is not known: nothing of that project goes.
func TestNothingGoesWhenHeldIsUnknown(t *testing.T) {
	w := &world{
		runs: map[string][]*run.Run{"p": {ended("a", 50)}, "q": {ended("d", 50)}},
		fail: map[string]bool{"HeldRuns p": true},
	}
	_, err := w.deleter(Periods{Runs: 30 * day, Files: day}).Run(t.Context(), now)
	if err == nil || !slices.Equal(w.calls, []string{"row q d", "all q d"}) {
		t.Fatalf("%v, %v", w.calls, err)
	}
}
