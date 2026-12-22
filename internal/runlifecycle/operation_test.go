package runlifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/schedule"
)

// Three ticks of the hourly schedule operationFixture stores.
var (
	backfillFrom = time.Date(2026, 5, 29, 10, 0, 0, 0, time.UTC)
	backfillTo   = backfillFrom.Add(2 * time.Hour)
)

var sweepTrials = []map[string]any{{"lr": 1}, {"lr": 2}, {"lr": 3}}

// newOperationFixture is newTemplateSourceFixture with a finished run
// "source" whose step failed and an hourly schedule "hourly" of the version.
func newOperationFixture(t *testing.T) *templateSourceFixture {
	t.Helper()
	f := newTemplateSourceFixture(t)
	now := time.Now().UTC()
	if err := f.repos.Run.Create(f.ctx, &run.Run{ID: "source", ProjectID: "project-a", PipelineName: "nb", Status: run.StatusFailed, StartedAt: now, EndedAt: &now, PipelineYAML: sweepYAML, ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	if err := f.repos.Step.Upsert(f.ctx, &run.Step{ProjectID: "project-a", RunID: "source", StepName: "train", Status: run.StepFailed}); err != nil {
		t.Fatal(err)
	}
	if err := f.repos.Schedule.Create(f.ctx, &schedule.Schedule{ID: "hourly", ProjectID: "project-a", Name: "nb", VersionID: f.version.ID, ScheduleType: "cron", CronExpr: "0 * * * *", ParamsJSON: "{}", Enabled: true, NextRunAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return f
}

// startPaths is every way a request starts runs.
func startPaths(m *Manager) map[string]func(ctx context.Context, operationID string) ([]string, error) {
	one := func(id string, err error) ([]string, error) { return []string{id}, err }
	version := func(ctx context.Context) string {
		sc, _ := m.deps.ScheduleRepo.Get(ctx, "project-a", "hourly")
		return sc.VersionID
	}
	future := time.Now().Add(time.Hour)
	return map[string]func(context.Context, string) ([]string, error){
		"submit": func(ctx context.Context, op string) ([]string, error) {
			return one(m.StartRunFromAPI(ctx, RunRequest{YAML: sweepYAML, OperationID: op}))
		},
		"future submit": func(ctx context.Context, op string) ([]string, error) {
			req := RunRequest{YAML: sweepYAML, OperationID: op}
			req.Vars.ScheduledAt = &future
			return one(m.StartRunFromAPI(ctx, req))
		},
		"template run": func(ctx context.Context, op string) ([]string, error) {
			return one(m.StartRunFromAPI(ctx, RunRequest{TemplateVersionID: version(ctx), OperationID: op}))
		},
		"rerun": func(ctx context.Context, op string) ([]string, error) {
			return one(m.RerunRun(ctx, "project-a", "source", false, op))
		},
		"retry step": func(ctx context.Context, op string) ([]string, error) {
			return one(m.RetryStep(ctx, "project-a", "source", "train", op))
		},
		"sweep": func(ctx context.Context, op string) ([]string, error) {
			return m.StartSweep(ctx, "project-a", SweepRequest{TemplateVersionID: version(ctx), Experiment: "e", Trials: sweepTrials, OperationID: op})
		},
		"backfill": func(ctx context.Context, op string) ([]string, error) {
			return m.BackfillSchedule(ctx, "project-a", "hourly", backfillFrom, backfillTo, op)
		},
	}
}

func (f *templateSourceFixture) runIDs(t *testing.T) []string {
	t.Helper()
	runs, err := f.repos.Run.List(f.ctx, "project-a", run.RunFilter{})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	return ids
}

func (f *templateSourceFixture) expectNoDispatch(t *testing.T) {
	t.Helper()
	select {
	case task := <-f.backend.tasks:
		t.Fatalf("dispatched again: %+v", task)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestOperationStartsItsRunsOnce: on every start path the same operation run
// again answers with the runs it has, even when the request would no longer
// be accepted, and creates and dispatches nothing. Another operation, and a
// call without one, start new runs.
func TestOperationStartsItsRunsOnce(t *testing.T) {
	for name := range startPaths(&Manager{}) {
		t.Run(name, func(t *testing.T) {
			f := newOperationFixture(t)
			start := startPaths(f.m)[name]
			call := func(op string) []string {
				t.Helper()
				ids, err := start(f.ctx, op)
				if err != nil {
					t.Fatalf("start(%q): %v", op, err)
				}
				if name != "future submit" {
					for range ids {
						f.backend.next(t)
					}
				}
				return ids
			}
			operation := uuid.NewString()
			first := call(operation)
			if len(first) == 1 && first[0] != operation {
				t.Errorf("the only run of operation %s is %s", operation, first[0])
			}
			for _, id := range first {
				if _, err := uuid.Parse(id); err != nil {
					t.Errorf("run id %q: %v", id, err)
				}
			}

			stored := f.runIDs(t)
			f.m.deps.ValidatePipeline = func(*pipeline.Pipeline) error { return errors.New("no longer accepted") }
			again, err := start(f.ctx, operation)
			if err != nil || !slices.Equal(again, first) {
				t.Fatalf("the operation run again = %v, %v; want %v", again, err, first)
			}
			f.expectNoDispatch(t)
			if now := f.runIDs(t); len(now) != len(stored) {
				t.Fatalf("runs = %v, want the %d of the first attempt", now, len(stored))
			}
			f.m.deps.ValidatePipeline = acceptPipeline

			seen := slices.Clone(first)
			for _, op := range []string{uuid.NewString(), "", ""} {
				ids := call(op)
				if len(ids) != len(first) {
					t.Fatalf("start(%q) = %v, want %d runs", op, ids, len(first))
				}
				for _, id := range ids {
					if slices.Contains(seen, id) {
						t.Errorf("start(%q) answered run %s of an earlier call", op, id)
					}
				}
				seen = append(seen, ids...)
			}
		})
	}
}

// interruptingRunRepo ends the context at the n-th Create (1-based), as a
// server shutting down does.
type interruptingRunRepo struct {
	run.Repository
	n      int
	cancel context.CancelFunc
}

func (r *interruptingRunRepo) Create(ctx context.Context, rr *run.Run) error {
	if r.n--; r.n == 0 {
		r.cancel()
		return ctx.Err()
	}
	return r.Repository.Create(ctx, rr)
}

// TestInterruptedOperationContinues: a sweep and a backfill whose process
// went away after two runs keep them running, and the operation run again
// starts only the missing one.
func TestInterruptedOperationContinues(t *testing.T) {
	for _, name := range []string{"sweep", "backfill"} {
		t.Run(name, func(t *testing.T) {
			f := newOperationFixture(t)
			before := len(f.runIDs(t))
			operation := uuid.NewString()
			ctx, cancel := context.WithCancel(f.ctx)
			f.m.deps.RunRepo = &interruptingRunRepo{Repository: f.repos.Run, n: 3, cancel: cancel}
			if ids, err := startPaths(f.m)[name](ctx, operation); !errors.Is(err, context.Canceled) {
				t.Fatalf("interrupted %s = %v, %v; want context canceled", name, ids, err)
			}
			started := []string{f.backend.next(t).RunID, f.backend.next(t).RunID}
			for _, id := range started {
				if r, err := f.repos.Run.Get(f.ctx, "project-a", id); err != nil || r.Status != run.StatusRunning || !f.m.deps.Queue.IsTracking(id) {
					t.Fatalf("run %s started before the interruption = %+v, %v; want it running", id, r, err)
				}
			}

			f.m.deps.RunRepo = f.repos.Run
			ids, err := startPaths(f.m)[name](f.ctx, operation)
			if err != nil || len(ids) != 3 {
				t.Fatalf("the %s run again = %v, %v; want 3 runs", name, ids, err)
			}
			if !slices.Equal(ids[:2], started) {
				t.Errorf("the %s run again = %v, want it to begin with %v", name, ids, started)
			}
			if task := f.backend.next(t); task.RunID != ids[2] {
				t.Errorf("dispatched run %s, want only %s", task.RunID, ids[2])
			}
			f.expectNoDispatch(t)
			if got := len(f.runIDs(t)) - before; got != 3 {
				t.Errorf("the %s has %d runs, want 3", name, got)
			}
		})
	}
}

// lateRunRepo hides the first Get, so the caller goes on to Create a run
// that another attempt has created meanwhile.
type lateRunRepo struct {
	run.Repository
	hidden bool
}

func (r *lateRunRepo) Get(ctx context.Context, projectID, id string) (*run.Run, error) {
	if !r.hidden {
		r.hidden = true
		return nil, nil
	}
	return r.Repository.Get(ctx, projectID, id)
}

// TestOperationRaceStartsOneRun: two attempts of one operation both see no
// run and both create it. The primary key lets one through; the other
// answers with the same run and dispatches nothing.
func TestOperationRaceStartsOneRun(t *testing.T) {
	f := newTemplateSourceFixture(t)
	req := RunRequest{YAML: sweepYAML, OperationID: uuid.NewString()}
	first, err := f.m.StartRunFromAPI(f.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	f.backend.next(t)

	f.m.deps.RunRepo = &lateRunRepo{Repository: f.repos.Run}
	second, err := f.m.StartRunFromAPI(f.ctx, req)
	if err != nil || second != first {
		t.Fatalf("the losing attempt = %q, %v; want %q", second, err, first)
	}
	if ids := f.runIDs(t); len(ids) != 1 {
		t.Fatalf("runs = %v, want one", ids)
	}
	f.expectNoDispatch(t)
}

// TestNextScheduleTime: UTC whatever the zone asked in, and an expression
// that does not parse or never fires is an error, not the zero time.
func TestNextScheduleTime(t *testing.T) {
	seoul := time.FixedZone("KST", 9*60*60)
	from := time.Date(2026, 1, 2, 3, 0, 0, 0, seoul) // 2026-01-01 18:00 UTC
	next, err := NextScheduleTime("0 2 * * *", from)
	if want := time.Date(2026, 1, 2, 2, 0, 0, 0, time.UTC); err != nil || !next.Equal(want) || next.Location() != time.UTC {
		t.Fatalf("next = %v, %v; want %v", next, err, want)
	}
	for _, expr := range []string{"", "* * *", "61 * * * *", "0 0 31 2 *"} {
		if next, err := NextScheduleTime(expr, from); err == nil {
			t.Errorf("NextScheduleTime(%q) = %v, want an error", expr, next)
		}
	}
}

// TestBackfillOfAnExpressionThatNeverFires: it is refused and starts nothing.
func TestBackfillOfAnExpressionThatNeverFires(t *testing.T) {
	f := newOperationFixture(t)
	now := time.Now().UTC()
	if err := f.repos.Schedule.Create(f.ctx, &schedule.Schedule{ID: "never", ProjectID: "project-a", Name: "nb", VersionID: f.version.ID, ScheduleType: "cron", CronExpr: "0 0 31 2 *", ParamsJSON: "{}", Enabled: true, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	before := len(f.runIDs(t))
	ids, err := f.m.BackfillSchedule(f.ctx, "project-a", "never", backfillFrom, backfillTo, "")
	if err == nil || len(f.runIDs(t)) != before {
		t.Fatalf("backfill = %v, %v with %d new runs; want an error and none", ids, err, len(f.runIDs(t))-before)
	}
}

// brokenRunRepo is a runs table that does not answer a lookup.
type brokenRunRepo struct{ run.Repository }

var errRunsUnavailable = errors.New("runs: disk I/O error")

func (brokenRunRepo) Get(context.Context, string, string) (*run.Run, error) {
	return nil, errRunsUnavailable
}

// TestRerunKeepsALookupFailure: a source run that could not be read is not a
// run that does not exist.
func TestRerunKeepsALookupFailure(t *testing.T) {
	f := newOperationFixture(t)
	rerun := map[string]func(runID string) error{
		"rerun": func(runID string) error { _, err := f.m.RerunRun(f.ctx, "project-a", runID, false, ""); return err },
		"retry step": func(runID string) error {
			_, err := f.m.RetryStep(f.ctx, "project-a", runID, "train", "")
			return err
		},
	}
	for name, start := range rerun {
		f.m.deps.RunRepo = f.repos.Run
		if err := start("none"); !errors.Is(err, run.ErrNotFound) {
			t.Errorf("%s of a missing run: %v, want ErrNotFound", name, err)
		}
		f.m.deps.RunRepo = brokenRunRepo{f.repos.Run}
		if err := start("source"); !errors.Is(err, errRunsUnavailable) {
			t.Errorf("%s with a failing store: %v, want its error", name, err)
		}
	}
}
