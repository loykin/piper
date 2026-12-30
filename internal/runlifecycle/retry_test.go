package runlifecycle

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
)

const threeStepYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: three
spec:
  steps:
    - name: prep
      run:
        command: ["true"]
    - name: train
      depends_on: [prep]
      run:
        command: ["true"]
    - name: report
      depends_on: [train]
      run:
        command: ["true"]
`

// finish takes the next dispatched task, checks which one it is and reports
// status for it.
func (f *templateSourceFixture) finish(t *testing.T, step string, attempt int, status string) *proto.Task {
	t.Helper()
	task := f.backend.next(t)
	if task.StepName != step || task.Attempt != attempt {
		t.Fatalf("dispatched %s attempt %d, want %s attempt %d", task.StepName, task.Attempt, step, attempt)
	}
	now := time.Now().UTC()
	if err := f.m.deps.Queue.Complete(f.ctx, proto.TaskResult{TaskID: task.ID, Status: status, Error: "because", StartedAt: now, EndedAt: now, Attempt: attempt}); err != nil {
		t.Fatal(err)
	}
	return task
}

func (f *templateSourceFixture) wantRun(t *testing.T, id, status string) *run.Run {
	t.Helper()
	r, err := f.repos.Run.Get(f.ctx, "project-a", id)
	if err != nil || r == nil || r.Status != status || (r.EndedAt == nil) != (status == run.StatusRunning) {
		t.Fatalf("run = %+v, %v; want %s", r, err, status)
	}
	return r
}

// restart replaces the queue with an empty one, as a server restart does.
func (f *templateSourceFixture) restart(t *testing.T) {
	t.Helper()
	q := queue.NewQueue(context.Background(), f.repos.Run, f.repos.Step)
	t.Cleanup(func() { _ = q.Close(context.Background()) })
	q.SetBackend(f.backend)
	f.m.deps.Queue = q
}

// TestRetryContinuesTheRun: only the unfinished steps of the same run run
// again, as their next attempt, also when it fails a second time or the
// server stops right after the run was reopened.
func TestRetryContinuesTheRun(t *testing.T) {
	f := newTemplateSourceFixture(t)
	id, err := f.m.StartRunFromAPI(f.ctx, RunRequest{YAML: threeStepYAML})
	if err != nil {
		t.Fatal(err)
	}
	f.finish(t, "prep", 1, proto.TaskStatusDone)
	f.finish(t, "train", 1, proto.TaskStatusFailed)
	startedAt := f.wantRun(t, id, run.StatusFailed).StartedAt

	if err := f.m.RetryRun(f.ctx, "project-a", id); err != nil {
		t.Fatal(err)
	}
	f.wantRun(t, id, run.StatusRunning)
	if err := f.m.RetryRun(f.ctx, "project-a", id); !errors.Is(err, run.ErrNotFailed) || !strings.Contains(err.Error(), "the run is running") {
		t.Fatalf("retry of a running run = %v, want ErrNotFailed naming its status", err)
	}
	f.finish(t, "train", 2, proto.TaskStatusFailed)
	f.wantRun(t, id, run.StatusFailed)

	// Reopened, but the server stopped before the queue had the run.
	if applied, err := f.repos.Run.ReopenFailed(f.ctx, "project-a", id); err != nil || !applied {
		t.Fatalf("ReopenFailed = %v, %v", applied, err)
	}
	f.restart(t)
	f.m.RecoverInterruptedRuns(f.ctx)
	f.finish(t, "train", 3, proto.TaskStatusDone)
	f.finish(t, "report", 1, proto.TaskStatusDone)
	if r := f.wantRun(t, id, run.StatusSuccess); !r.StartedAt.Equal(startedAt) {
		t.Errorf("started_at = %v, want %v", r.StartedAt, startedAt)
	}
	if err := f.m.RetryRun(f.ctx, "project-a", id); !errors.Is(err, run.ErrNotFailed) {
		t.Errorf("retry of a successful run = %v, want ErrNotFailed", err)
	}
	if ids := f.runIDs(t); len(ids) != 1 {
		t.Errorf("runs = %v, want one", ids)
	}
	f.expectNoDispatch(t)
}

// TestRestartLeavesAFailedStepFailed: a run whose sibling step was still
// running when the server stopped.
func TestRestartLeavesAFailedStepFailed(t *testing.T) {
	f := newTemplateSourceFixture(t)
	now := time.Now().UTC()
	if err := f.repos.Run.Create(f.ctx, &run.Run{ID: "r", ProjectID: "project-a", PipelineName: "three", Status: run.StatusRunning, StartedAt: now, PipelineYAML: threeStepYAML, ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	for step, status := range map[string]string{"prep": run.StepDone, "train": run.StepFailed, "report": run.StepPending} {
		if err := f.repos.Step.Upsert(f.ctx, &run.Step{ProjectID: "project-a", RunID: "r", StepName: step, Status: status, Attempts: 1}); err != nil {
			t.Fatal(err)
		}
	}
	f.m.RecoverInterruptedRuns(f.ctx)
	f.wantRun(t, "r", run.StatusFailed)
	f.expectNoDispatch(t)
}

// brokenStepRepo is a steps table that does not answer.
type brokenStepRepo struct{ run.StepRepository }

func (brokenStepRepo) List(context.Context, string, string) ([]*run.Step, error) {
	return nil, errors.New("steps: disk I/O error")
}

// TestContinueWithoutStepRowsRunsNothing: a run whose step rows cannot be
// read stays running and is continued by a later pass, not started over.
func TestContinueWithoutStepRowsRunsNothing(t *testing.T) {
	f := newOperationFixture(t)
	f.m.deps.StepRepo = brokenStepRepo{f.repos.Step}
	if err := f.m.RetryRun(f.ctx, "project-a", "source"); err != nil {
		t.Fatal(err)
	}
	f.expectNoDispatch(t)
	f.wantRun(t, "source", run.StatusRunning)
	f.m.deps.StepRepo = f.repos.Step
	f.m.RecoverInterruptedRuns(f.ctx)
	if task := f.backend.next(t); task.RunID != "source" {
		t.Fatalf("dispatched %+v, want the retried run", task)
	}
}

// TestRunInputsSurvive: recovery, Retry and Rerun hand a step the variables
// and parameters of the first start; only Rerun has its own start time.
func TestRunInputsSurvive(t *testing.T) {
	f := newTemplateSourceFixture(t)
	pl, err := pipeline.Parse([]byte(sweepYAML))
	if err != nil {
		t.Fatal(err)
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	scheduledAt := time.Date(2026, 5, 29, 10, 0, 0, 0, time.UTC)
	intervalEnd := scheduledAt.Add(time.Hour)
	id, err := f.m.StartRun(f.ctx, pl, dag, StartRunOptions{
		ProjectID: "project-a", ScheduleID: "hourly", Experiment: "exp", Name: " night ", YAML: sweepYAML,
		Params: map[string]any{"lr": 0.5},
		Vars:   proto.BuiltinVars{ScheduledAt: &scheduledAt, DataIntervalEnd: &intervalEnd},
	})
	if err != nil {
		t.Fatal(err)
	}
	inputs := func(task *proto.Task) []any {
		out := []any{task.RunParams}
		for _, v := range []*time.Time{task.Vars.ScheduledAt, task.Vars.DataIntervalEnd, task.Vars.RunStartedAt} {
			if v == nil {
				t.Fatalf("task variables = %+v, want all set", task.Vars)
			}
			out = append(out, v.UTC().Format(time.RFC3339Nano))
		}
		return out
	}
	first := inputs(f.finish(t, "train", 1, proto.TaskStatusFailed))

	if err := f.m.RetryRun(f.ctx, "project-a", id); err != nil {
		t.Fatal(err)
	}
	if got := inputs(f.finish(t, "train", 2, proto.TaskStatusFailed)); !reflect.DeepEqual(got, first) {
		t.Errorf("retry inputs = %v, want %v", got, first)
	}
	if _, err := f.repos.Run.ReopenFailed(f.ctx, "project-a", id); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	f.m.RecoverInterruptedRuns(f.ctx)
	if got := inputs(f.finish(t, "train", 3, proto.TaskStatusDone)); !reflect.DeepEqual(got, first) {
		t.Errorf("recovery inputs = %v, want %v", got, first)
	}

	rerunID, err := f.m.RerunRun(f.ctx, "project-a", id, "")
	if err != nil {
		t.Fatal(err)
	}
	again := inputs(f.finish(t, "train", 1, proto.TaskStatusDone))
	if !reflect.DeepEqual(again[:3], first[:3]) || again[3] == first[3] {
		t.Errorf("rerun inputs = %v, want %v with a new start time", again, first)
	}
	if r := f.wantRun(t, rerunID, run.StatusSuccess); r.Experiment != "exp" || r.Name != "night" || r.ScheduleID != "" {
		t.Errorf("rerun = experiment %q name %q schedule %q, want exp, night and no schedule", r.Experiment, r.Name, r.ScheduleID)
	}
}
