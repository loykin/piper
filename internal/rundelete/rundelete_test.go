package rundelete

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/schedule"
)

var now = time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// world records the calls to the parts a deleter uses. fail names the calls
// that fail, such as "row p r1"; marked is what Deleting answers.
type world struct {
	projects  []string
	schedules []*schedule.Schedule
	marked    map[string][]run.Deleting
	fail      map[string]bool
	calls     []string
	due       run.Due
	toMark    int // what MarkDue still finds
}

func (w *world) call(parts ...string) error {
	c := strings.Join(parts, " ")
	w.calls = append(w.calls, c)
	if w.fail[c] {
		return fmt.Errorf("%s failed", c)
	}
	return nil
}

type projects struct{ *world }

func (p projects) List(context.Context) ([]*project.ExecutionProject, error) {
	var out []*project.ExecutionProject
	for _, id := range p.projects {
		out = append(out, &project.ExecutionProject{ID: id})
	}
	return out, nil
}
func (w *world) ListWithMaxRuns(context.Context) ([]*schedule.Schedule, error) {
	return w.schedules, nil
}
func (w *world) MarkDue(_ context.Context, p string, due run.Due, limit int) (int, error) {
	w.due = due
	n := min(limit, w.toMark)
	w.toMark -= n
	return n, w.call("due", p)
}
func (w *world) MarkOver(_ context.Context, p, s string, keep, _ int) (int, error) {
	return 0, w.call("over", p, s, fmt.Sprint(keep))
}
func (w *world) Deleting(_ context.Context, p, after string, limit int) ([]run.Deleting, error) {
	var out []run.Deleting
	for _, r := range w.marked[p] {
		if r.ID > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}
func (w *world) FilesDeleted(_ context.Context, p, id string, _ time.Time) error {
	return w.call("done", p, id)
}
func (w *world) DeleteRun(_ context.Context, p, id string) error { return w.call("row", p, id) }
func (w *world) PurgeRuns(_ context.Context, p string, ids []string) error {
	return w.call("metrics", p, strings.Join(ids, ","))
}

type files struct{ *world }

func (f files) DeleteRun(_ context.Context, p, id string) error { return f.call("files", p, id) }

func (w *world) deleter(p Periods) *Deleter {
	return New(Deps{Projects: projects{w}, Schedules: w, Runs: w, Files: files{w}, Metrics: w, Periods: p})
}

func (w *world) expect(t *testing.T, calls ...string) {
	t.Helper()
	if !slices.Equal(w.calls, calls) {
		t.Errorf("calls = %q\nwant    %q", w.calls, calls)
	}
}

func TestOrder(t *testing.T) {
	w := &world{
		projects:  []string{"p"},
		schedules: []*schedule.Schedule{{ID: "s", ProjectID: "p", MaxRuns: 2}},
		marked:    map[string][]run.Deleting{"p": {{ID: "a", Deletion: run.DeletionFiles}, {ID: "b", Deletion: run.DeletionRun}, {ID: "c", Deletion: run.DeletionRun}}},
	}
	done, err := w.deleter(Periods{Runs: 30 * day}).Run(t.Context(), now)
	if err != nil || done["run_files"] != 1 || done["runs"] != 2 {
		t.Errorf("done = %v, %v", done, err)
	}
	if !w.due.Runs.Equal(now.Add(-30*day)) || !w.due.Files.IsZero() {
		t.Errorf("due = %+v", w.due)
	}
	// The row is last: until then it says what is left.
	w.expect(t, "due p", "over p s 2", "files p a", "done p a", "files p b", "files p c", "metrics p b,c", "row p b", "row p c")
}

// One failure keeps what it is about, stops nothing else and is told.
func TestAFailureKeepsTheRow(t *testing.T) {
	marked := map[string][]run.Deleting{"p": {{ID: "a", Deletion: run.DeletionRun}, {ID: "b", Deletion: run.DeletionRun}}, "q": {{ID: "c", Deletion: run.DeletionRun}}}
	rest := []string{"files q c", "metrics q c", "row q c"}
	for fail, calls := range map[string][]string{
		"due p":         {"files p a", "files p b", "metrics p a,b", "row p a", "row p b"},
		"files p a":     {"files p a", "files p b", "metrics p b", "row p b"},
		"metrics p a,b": {"files p a", "files p b", "metrics p a,b"},
		"row p a":       {"files p a", "files p b", "metrics p a,b", "row p a", "row p b"},
	} {
		w := &world{projects: []string{"p", "q"}, marked: marked, fail: map[string]bool{fail: true}}
		_, err := w.deleter(Periods{}).Run(t.Context(), now)
		if err == nil || !strings.Contains(err.Error(), fail+" failed") {
			t.Errorf("%s: err = %v", fail, err)
		}
		w.expect(t, slices.Concat([]string{"due p", "due q"}, calls, rest)...)
	}
}

func TestAPassGoesOnUntilNothingIsDue(t *testing.T) {
	w := &world{projects: []string{"p"}, marked: map[string][]run.Deleting{}, toMark: 2*batch + 1}
	for i := range 2*batch + 1 {
		w.marked["p"] = append(w.marked["p"], run.Deleting{ID: fmt.Sprintf("%04d", i), Deletion: run.DeletionRun})
	}
	done, err := w.deleter(Periods{Runs: day}).Run(t.Context(), now)
	if err != nil || done["runs"] != 2*batch+1 || w.toMark != 0 {
		t.Fatalf("done = %v, %v; %d not marked", done, err, w.toMark)
	}
}
