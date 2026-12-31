package rundelete_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectfiles"
	"github.com/loykin/piper/internal/rundelete"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/tensorboard"
)

// One deletion cannot be undone, and what it takes depends on the order of what
// happened before. So steps in any order go to the real database and files, and
// a model beside them says what must be left.

const (
	hour    = time.Hour
	proj    = "p"
	maxRuns = 2 // of the schedule
)

// want is what the model knows of a run.
type want struct {
	pipeline       string
	status         string
	scheduled      bool
	started, ended int // hours; ended only when not running
	keep           bool
	deletion       string
}

var errInjected = errors.New("injected")

type rig struct {
	t       *testing.T
	repos   *execstore.Repos
	files   *projectfiles.Files
	store   storage.Store
	out     string
	stats   *statsstore.Store
	runs    map[string]*want
	uses    map[string]string // service or TensorBoard -> run
	now     int
	periods [2]int // days: runs, files; 0 is never
	// failAt counts down the calls of a pass to the one that fails; after says
	// whether that one did its work before.
	failAt int
	after  bool
	log    []string
}

var epoch = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func at(h int) time.Time { return epoch.Add(time.Duration(h) * hour) }

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatalf("%v\n%s", err, strings.Join(r.log, "\n"))
	}
}

func (r *rig) fatalf(format string, a ...any) {
	r.t.Helper()
	r.t.Fatalf(format+"\n%s", append(a, strings.Join(r.log, "\n"))...)
}

func newRig(t *testing.T) *rig {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	out := t.TempDir()
	local, err := storage.NewLocal(filepath.Join(out, "store"))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, repos: repos, files: projectfiles.New(local, out), store: local, out: out,
		stats: &statsstore.Store{Metrics: repos.Stats}, runs: map[string]*want{}, uses: map[string]string{}, now: 1000}
	r.must(repos.Project.Create(t.Context(), proj))
	// The same names in another project, which nothing here may touch.
	r.must(repos.Project.Create(t.Context(), "other"))
	r.create("other", "r00", "a", "", 1)
	r.must(repos.Run.SetKeep(t.Context(), "other", "r00", true))
	r.setPeriods(0, 0)
	return r
}

func (r *rig) create(projectID, id, pipeline, scheduleID string, started int) {
	ctx := r.t.Context()
	r.must(r.repos.Run.Create(ctx, &run.Run{ID: id, ProjectID: projectID, PipelineName: pipeline, ScheduleID: scheduleID, Status: run.StatusRunning, StartedAt: at(started)}))
	r.must(r.repos.Step.Upsert(ctx, &run.Step{ProjectID: projectID, RunID: id, StepName: "s", Status: run.StepRunning}))
	r.must(r.stats.Metrics.AppendMetrics(ctx, []statsstore.MetricPoint{{ProjectID: projectID, RunID: id, StepName: "s", Key: "k", Value: 1, Ts: at(started)}}))
	r.must(r.store.Put(ctx, objectkey.Artifact(projectID, id, "s", "m")+"/w", strings.NewReader("w"), 1))
	r.must(os.MkdirAll(r.work(projectID, id), 0o755))
}

func (r *rig) work(projectID, id string) string {
	return filepath.Dir(objectkey.StepWorkspace(objectkey.WorkRoot(r.out), projectID, id, "s"))
}

// The parts of a deleter, each call of which may fail.
func (r *rig) call(do func() error) error {
	r.failAt--
	if r.failAt == 0 {
		if r.after {
			r.must(do())
		}
		return errInjected
	}
	return do()
}

type runsPart struct{ *rig }

func (p runsPart) MarkDue(ctx context.Context, projectID string, due run.Due, limit int) (n int, err error) {
	err = p.call(func() (err error) { n, err = p.repos.MarkDue(ctx, projectID, due, limit); return })
	return n, err
}
func (p runsPart) MarkOver(ctx context.Context, projectID, scheduleID string, keep, limit int) (n int, err error) {
	err = p.call(func() (err error) { n, err = p.repos.MarkOver(ctx, projectID, scheduleID, keep, limit); return })
	return n, err
}
func (p runsPart) Deleting(ctx context.Context, projectID, after string, limit int) (out []run.Deleting, err error) {
	err = p.call(func() (err error) { out, err = p.repos.Deleting(ctx, projectID, after, limit); return })
	return out, err
}
func (p runsPart) FilesDeleted(ctx context.Context, projectID, id string, t time.Time) error {
	return p.call(func() error { return p.repos.FilesDeleted(ctx, projectID, id, t) })
}
func (p runsPart) DeleteRun(ctx context.Context, projectID, id string) error {
	return p.call(func() error { return p.repos.DeleteRun(ctx, projectID, id) })
}

func (p runsPart) CountDue(ctx context.Context, projectID string, due run.Due) (run.DueCount, error) {
	return p.repos.CountDue(ctx, projectID, due)
}
func (p runsPart) HeldBy(ctx context.Context, projectID, id string) (string, error) {
	return p.repos.HeldBy(ctx, projectID, id)
}

type filesPart struct{ *rig }

func (p filesPart) DeleteRun(ctx context.Context, projectID, id string) error {
	return p.call(func() error { return p.files.DeleteRun(ctx, projectID, id) })
}

type metricsPart struct{ *rig }

func (p metricsPart) PurgeRuns(ctx context.Context, projectID string, ids []string) error {
	return p.call(func() error { return p.stats.PurgeRuns(ctx, projectID, ids) })
}

type schedules struct{}

func (schedules) ListWithMaxRuns(context.Context) ([]*schedule.Schedule, error) {
	return []*schedule.Schedule{{ID: "sch", ProjectID: proj, MaxRuns: maxRuns}}, nil
}

type projects struct{ project.ExecutionRepository }

// held says why the model keeps a run, "" when it does not.
func (r *rig) held(id string) string {
	w := r.runs[id]
	if w.keep {
		return run.HeldByKeep
	}
	for _, used := range r.uses {
		if used == id {
			return run.HeldByUse
		}
	}
	if w.status == run.StatusSuccess {
		newest := id
		for other, o := range r.runs {
			if n := r.runs[newest]; o.status == run.StatusSuccess && o.pipeline == w.pipeline && (o.started > n.started || o.started == n.started && other > newest) {
				newest = other
			}
		}
		if newest == id {
			return run.HeldByNewest
		}
	}
	return ""
}

// due is what a pass now makes of every run: its deletion, or "gone".
func (r *rig) due() map[string]string {
	over := map[string]bool{}
	var ended []string
	for id, w := range r.runs {
		if w.scheduled && w.status != run.StatusRunning && !w.keep {
			ended = append(ended, id)
		}
	}
	slices.SortFunc(ended, func(a, b string) int {
		if d := r.runs[b].started - r.runs[a].started; d != 0 {
			return d
		}
		return strings.Compare(b, a)
	})
	for i, id := range ended {
		over[id] = i >= maxRuns
	}
	out := map[string]string{}
	for id, w := range r.runs {
		out[id] = w.deletion
		late := func(period int) bool { return period > 0 && w.ended < r.now-period*24 }
		if w.status != run.StatusRunning && r.held(id) == "" {
			switch {
			case late(r.periods[0]) || over[id]:
				out[id] = run.DeletionRun
			case late(r.periods[1]) && w.deletion == "":
				out[id] = run.DeletionFiles
			}
		}
		switch out[id] {
		case run.DeletionRun:
			out[id] = "gone"
		case run.DeletionFiles:
			out[id] = run.DeletionFilesDone
		}
	}
	return out
}

// deleter takes the periods from the project's row; those of the installation
// would take everything.
func (r *rig) deleter() *rundelete.Deleter {
	return rundelete.New(rundelete.Deps{
		Projects: projects{r.repos.Project}, Schedules: schedules{}, Runs: runsPart{r}, Files: filesPart{r}, Metrics: metricsPart{r},
		Settings: r.repos, Periods: rundelete.Periods{Runs: 1, Files: 1},
	})
}

// preview must tell what the periods alone will take.
func (r *rig) preview() {
	setting, _, err := r.repos.RetentionOf(r.t.Context(), proj)
	r.must(err)
	got, err := r.deleter().Preview(r.t.Context(), proj, setting, at(r.now))
	r.must(err)
	var want run.DueCount
	for id, w := range r.runs {
		late := func(period int) bool { return period > 0 && w.ended < r.now-period*24 }
		whole, files := late(r.periods[0]) && w.deletion != run.DeletionRun, late(r.periods[1]) && w.deletion == ""
		if w.status == run.StatusRunning || !whole && !files {
			continue
		}
		by := r.held(id)
		if one, err := r.repos.HeldBy(r.t.Context(), proj, id); err != nil || one != by {
			r.fatalf("%s is held by %q, %v; want %q", id, one, err, by)
		}
		switch {
		case by == run.HeldByKeep:
			want.Kept.Keep++
		case by == run.HeldByUse:
			want.Kept.InUse++
		case by == run.HeldByNewest:
			want.Kept.Newest++
		default:
			if whole {
				want.Runs++
			} else {
				want.Files++
			}
			if ended := at(w.ended); want.Oldest == nil || ended.Before(*want.Oldest) {
				want.Oldest = &ended
			}
		}
	}
	if (got.Oldest == nil) != (want.Oldest == nil) || got.Oldest != nil && !got.Oldest.Equal(*want.Oldest) {
		r.fatalf("oldest = %v, want %v", got.Oldest, want.Oldest)
	}
	got.Oldest, want.Oldest = nil, nil
	if got != want {
		r.fatalf("preview = %+v, want %+v", got, want)
	}
}

func (r *rig) pass(failAt int, after bool) {
	r.failAt, r.after = failAt, after
	expected := r.due()
	r.preview()
	_, err := r.deleter().Run(r.t.Context(), at(r.now))
	failed := r.failAt <= 0 && failAt > 0
	if (err != nil) != failed || err != nil && !errors.Is(err, errInjected) {
		r.fatalf("pass = %v, a call failed: %v", err, failed)
	}
	for id, end := range expected {
		w := r.runs[id]
		if failed { // it may be anywhere on the way there, and nothing else may be
			got, err := r.repos.Run.Get(r.t.Context(), proj, id)
			r.must(err)
			now := "gone"
			if got != nil {
				now = got.Deletion
			}
			way := []string{w.deletion}
			switch {
			case end == "gone":
				way = append(way, run.DeletionRun, "gone")
				// Marked for its files, now or before, and not for the rest.
				if w.deletion == "" || w.deletion == run.DeletionFiles {
					way = append(way, run.DeletionFiles, run.DeletionFilesDone)
				}
			case end == run.DeletionFilesDone:
				way = append(way, run.DeletionFiles, end)
			}
			if !slices.Contains(way, now) {
				r.fatalf("after a failure %s is %q; from %q to %q", id, now, w.deletion, end)
			}
			end = now
		}
		if end == "gone" {
			delete(r.runs, id)
			continue
		}
		w.deletion = end
	}
}

// check compares everything stored with the model.
func (r *rig) check() {
	ctx := r.t.Context()
	page, err := r.repos.Run.List(ctx, proj, run.RunFilter{})
	r.must(err)
	var ids []string
	for _, got := range page.Items {
		w := r.runs[got.ID]
		if w == nil || got.Deletion != w.deletion || got.Status != w.status || got.Keep != w.keep || (got.FilesDeletedAt != nil) != (w.deletion == run.DeletionFilesDone) && w.deletion != run.DeletionRun {
			r.fatalf("run %+v, want %+v", got, w)
		}
		ids = append(ids, got.ID)
	}
	if slices.Sort(ids); !slices.Equal(ids, slices.Sorted(maps.Keys(r.runs))) {
		r.fatalf("runs %v, want %v", ids, slices.Sorted(maps.Keys(r.runs)))
	}
	// No file, folder, metric or step without its run, and all of a whole one.
	parts := map[string][]string{}
	for _, table := range []string{"steps", "run_metrics"} {
		var have []string
		r.must(r.repos.SQLX().SelectContext(ctx, &have, `SELECT run_id FROM `+table+` WHERE project_id=? ORDER BY run_id`, proj))
		parts[table] = have
	}
	// Both have the folders runs/<name>/<id>.
	for part, root := range map[string]string{"files": r.store.(*storage.LocalStore).Root(), "work": objectkey.WorkRoot(r.out)} {
		folders, err := filepath.Glob(filepath.Join(objectkey.LocalPath(root, objectkey.Project(proj)), "runs", "*", "*"))
		r.must(err)
		parts[part] = []string{}
		for _, folder := range folders {
			parts[part] = append(parts[part], filepath.Base(folder))
		}
	}
	for part, have := range parts {
		for id, w := range r.runs {
			whole := w.deletion == "" || part == "steps" || part == "run_metrics" && w.deletion != run.DeletionRun
			if whole && !slices.Contains(have, id) {
				r.fatalf("%s is %q and has no %s", id, w.deletion, part)
			}
		}
		for _, id := range have {
			if w := r.runs[id]; w == nil || w.deletion == run.DeletionFilesDone && (part == "files" || part == "work") {
				r.fatalf("%s left of %s", part, id)
			}
		}
	}
	for name, id := range r.uses {
		if w := r.runs[id]; w == nil || w.deletion != "" {
			r.fatalf("%s uses %s, which is %+v", name, id, w)
		}
	}
	if got, err := r.repos.Run.Get(ctx, "other", "r00"); err != nil || got == nil || got.Deletion != "" {
		r.fatalf("the other project's run = %+v, %v", got, err)
	}
	if _, err := os.Stat(r.work("other", "r00")); err != nil {
		r.fatalf("the other project's files: %v", err)
	}
}

// step does what two bytes say.
func (r *rig) step(op, arg byte) {
	ctx := r.t.Context()
	ids := slices.Sorted(maps.Keys(r.runs))
	pick := ""
	if len(ids) > 0 {
		pick = ids[int(arg)%len(ids)]
	}
	refused := func(what string, err error) bool {
		w := r.runs[pick]
		if (err != nil) != (w.deletion != "") || err != nil && !errors.Is(err, run.ErrDeleted) {
			r.fatalf("%s of %s, which is %q: %v", what, pick, w.deletion, err)
		}
		return err != nil
	}
	r.log = append(r.log, fmt.Sprintf("%d: op %d %d on %s", r.now, op%10, arg, pick))
	switch op % 10 {
	case 0, 1: // a run, most of them end at once
		id := fmt.Sprintf("r%02d", len(r.log))
		w := &want{pipeline: string("ab"[arg&1]), scheduled: arg&2 != 0, started: r.now, status: run.StatusRunning}
		scheduleID := ""
		if w.scheduled {
			scheduleID = "sch"
		}
		r.create(proj, id, w.pipeline, scheduleID, r.now)
		r.runs[id] = w
		if arg&12 != 0 {
			r.end(id, arg&16 != 0)
		}
	case 2: // one that runs ends
		if pick != "" && r.runs[pick].status == run.StatusRunning {
			r.end(pick, arg&16 != 0)
		}
	case 3: // a service or TensorBoard of a run; the same name again moves it
		if pick == "" {
			return
		}
		if arg&1 == 0 {
			name := fmt.Sprintf("svc%d", arg>>6)
			if !refused("deploy", r.repos.Serving.Upsert(ctx, &serving.Service{ProjectID: proj, Name: name, RunID: pick, Status: serving.StatusStopped})) {
				r.uses[name] = pick
			}
			return
		}
		name := fmt.Sprintf("tb%d", len(r.log))
		if !refused("TensorBoard", r.repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: proj, Name: name, RunID: pick, Status: tensorboard.StatusStopped})) {
			r.uses[name] = pick
		}
	case 4: // it goes
		names := slices.Sorted(maps.Keys(r.uses))
		if len(names) == 0 {
			return
		}
		name := names[int(arg)%len(names)]
		if strings.HasPrefix(name, "svc") {
			r.must(r.repos.Serving.Delete(ctx, proj, name))
		} else {
			r.must(r.repos.TensorBoard.Delete(ctx, proj, name))
		}
		delete(r.uses, name)
	case 5:
		if pick == "" {
			return
		}
		w := r.runs[pick]
		err := r.repos.Run.SetKeep(ctx, proj, pick, !w.keep)
		if (err != nil) != (w.deletion == run.DeletionRun) {
			r.fatalf("Keep of %s, which is %q: %v", pick, w.deletion, err)
		}
		if err == nil {
			w.keep = !w.keep
		}
	case 6:
		if pick == "" {
			return
		}
		w := r.runs[pick]
		again, err := r.repos.Run.ReopenFailed(ctx, proj, pick)
		if err != nil || again != (w.status == run.StatusFailed && w.deletion == "") {
			r.fatalf("Retry of %s, %+v = %v, %v", pick, w, again, err)
		}
		if again {
			w.status = run.StatusRunning
		}
	case 7:
		runs, files := int(arg&7), int(arg>>3&7)
		if runs > 0 && files > runs {
			files = runs
		}
		r.setPeriods(runs, files)
	case 8:
		r.now += int(arg % 72)
	case 9:
		r.pass(int(arg%16), arg&16 != 0) // 0 fails at none
	}
	r.check()
}

func (r *rig) setPeriods(runs, files int) {
	r.periods = [2]int{runs, files}
	r.must(r.deleter().Set(r.t.Context(), proj, rundelete.Setting{RunDays: &runs, FilesDays: &files}))
}

func (r *rig) end(id string, success bool) {
	w := r.runs[id]
	w.status, w.ended = run.StatusFailed, r.now
	if success {
		w.status = run.StatusSuccess
	}
	t := at(r.now)
	ok, err := r.repos.Run.FinalizeStatusCAS(r.t.Context(), proj, id, w.status, &t)
	if err != nil || !ok {
		r.fatalf("end %s = %v, %v", id, ok, err)
	}
}

func play(t *testing.T, steps []byte) {
	r := newRig(t)
	for i := 0; i+1 < len(steps); i += 2 {
		r.step(steps[i], steps[i+1])
	}
	// Whatever happened, one pass without a failure leaves nothing half done.
	r.pass(0, false)
	r.check()
	for id, w := range r.runs {
		if w.deletion != "" && w.deletion != run.DeletionFilesDone {
			r.fatalf("%s is still %q", id, w.deletion)
		}
	}
}

func TestAnyOrder(t *testing.T) {
	for seed := range uint64(60) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(seed, 7))
			steps := make([]byte, 120)
			for i := range steps {
				steps[i] = byte(rng.UintN(256))
			}
			play(t, steps)
		})
	}
}

// go test -fuzz FuzzAnyOrder ./internal/rundelete
func FuzzAnyOrder(f *testing.F) {
	f.Add([]byte{0, 24, 0, 24, 7, 9, 8, 29, 9, 0, 9, 0})
	f.Fuzz(func(t *testing.T, steps []byte) {
		if len(steps) <= 200 {
			play(t, steps)
		}
	})
}
