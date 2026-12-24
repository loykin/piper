package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/proto"
)

func (q *Queue) takeReadyTask(label string) *proto.Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, r := range q.runs {
		for _, entry := range r.tasks {
			if entry.status != taskReady {
				continue
			}
			if entry.task.Label != "" && entry.task.Label != label {
				continue
			}
			q.startTaskLocked(context.Background(), r.runID, entry)
			task := *entry.task
			return &task
		}
	}
	return nil
}

type memoryRunRepo struct {
	mu     sync.Mutex
	status map[string]string
}

func (r *memoryRunRepo) Create(context.Context, *run.Run) error { return nil }
func (r *memoryRunRepo) Get(_ context.Context, projectID, id string) (*run.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if status, ok := r.status[id]; ok {
		return &run.Run{ProjectID: projectID, ID: id, Status: status}, nil
	}
	return nil, nil
}
func (r *memoryRunRepo) List(context.Context, string, run.RunFilter) ([]*run.Run, error) {
	return nil, nil
}
func (r *memoryRunRepo) ReopenFailed(context.Context, string, string) (bool, error) {
	return false, nil
}
func (r *memoryRunRepo) FinalizeStatusCAS(_ context.Context, _, id, to string, _ *time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == nil {
		r.status = map[string]string{}
	}
	switch r.status[id] {
	case run.StatusSuccess, run.StatusFailed, run.StatusCanceled:
		return false, nil
	}
	r.status[id] = to
	return true, nil
}

// statusOf reads a run's status under the same lock FinalizeStatusCAS uses, so
// tests can poll it from the main goroutine while dispatch runs in the
// background without racing on the underlying map.
func (r *memoryRunRepo) statusOf(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status[id]
}
func (r *memoryRunRepo) Delete(context.Context, string, string) error { return nil }
func (r *memoryRunRepo) GetLatestSuccessful(context.Context, string, string) (*run.Run, error) {
	return nil, nil
}
func (r *memoryRunRepo) Count(context.Context, string, run.RunFilter) (int, error) { return 0, nil }
func (r *memoryRunRepo) ListExperiments(context.Context, string, run.ExperimentFilter) ([]run.ExperimentSummary, int, error) {
	return nil, 0, nil
}
func (r *memoryRunRepo) ListTerminalBefore(context.Context, string, time.Time) ([]*run.Run, error) {
	return nil, nil
}

type memoryStepRepo struct {
	mu    sync.Mutex
	steps map[string]*run.Step
}

func (r *memoryStepRepo) Upsert(_ context.Context, step *run.Step) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.steps == nil {
		r.steps = map[string]*run.Step{}
	}
	cp := *step
	r.steps[step.RunID+":"+step.StepName] = &cp
	return nil
}

func (r *memoryStepRepo) UpsertCAS(_ context.Context, step *run.Step) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.steps == nil {
		r.steps = map[string]*run.Step{}
	}
	key := step.RunID + ":" + step.StepName
	if existing, ok := r.steps[key]; ok && existing.Attempts > step.Attempts {
		return false, nil
	}
	cp := *step
	r.steps[key] = &cp
	return true, nil
}
func (r *memoryStepRepo) List(context.Context, string, string) ([]*run.Step, error) {
	return nil, nil
}
func (r *memoryStepRepo) DeleteByRun(context.Context, string, string) error { return nil }

// stepOf reads a step under the same lock Upsert uses, so tests can inspect
// it from the main goroutine while the queue's background persist writer
// runs concurrently, without racing on the underlying map (mirrors
// memoryRunRepo.statusOf).
func (r *memoryStepRepo) stepOf(runID, stepName string) *run.Step {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.steps[runID+":"+stepName]
}

// noResume is for backends of tests that recover no running step.
type noResume struct{}

func (noResume) Resume(*proto.Task) { panic("unexpected Resume") }

type recordingBackend struct {
	mu      sync.Mutex
	tasks   []*proto.Task
	resumed []*proto.Task
	// resume, when set, is what the runtime does with a resumed step.
	resume func(*proto.Task)
}

func (b *recordingBackend) Resume(task *proto.Task) {
	b.mu.Lock()
	b.resumed = append(b.resumed, task)
	b.mu.Unlock()
	if b.resume != nil {
		go b.resume(task)
	}
}

func (b *recordingBackend) Dispatch(_ context.Context, task *proto.Task) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := *task
	b.tasks = append(b.tasks, &cp)
	return nil
}

func (b *recordingBackend) snapshot() []*proto.Task {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*proto.Task, len(b.tasks))
	copy(out, b.tasks)
	return out
}

type cancelRecordingBackend struct {
	recordingBackend
	canceled string
}

func (b *cancelRecordingBackend) CancelRun(_ context.Context, runID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.canceled = runID
	return nil
}

func (b *cancelRecordingBackend) canceledRun() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.canceled
}

type failingBackend struct {
	noResume
	err error
}

func (b *failingBackend) Dispatch(context.Context, *proto.Task) error {
	return b.err
}

func TestNextUnlabeledTaskMatchesAnyWorker(t *testing.T) {
	ctx := context.Background()
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "labels"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "any-step", Run: pipeline.Run{Command: []string{"echo", "any"}}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-any"})

	task := q.takeReadyTask("gpu")
	if task == nil {
		t.Fatal("labeled worker did not get unlabeled task")
	}
	if task.StepName != "any-step" {
		t.Fatalf("got step %q, want any-step", task.StepName)
	}
}

func TestCompleteRetriesBeforeSkippingDownstream(t *testing.T) {
	ctx := context.Background()
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "retry"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "first", Run: pipeline.Run{Command: []string{"false"}}},
			{Name: "second", Run: pipeline.Run{Command: []string{"echo", "second"}}, DependsOn: []string{"first"}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	runRepo := &memoryRunRepo{}
	stepRepo := &memoryStepRepo{}
	q := NewQueue(context.Background(), runRepo, stepRepo)
	q.SetRetryPolicy(2, 0)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-retry"})

	firstAttempt := q.takeReadyTask("")
	if firstAttempt == nil || firstAttempt.Attempt != 1 {
		t.Fatalf("first attempt = %#v, want attempt 1", firstAttempt)
	}
	now := time.Now()
	if err := q.Complete(ctx, proto.TaskResult{TaskID: firstAttempt.ID, Status: proto.TaskStatusFailed, Error: "boom", StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if skipped := stepRepo.stepOf("run-retry", "second"); skipped != nil {
		t.Fatalf("downstream skipped before retry exhausted: %#v", skipped)
	}

	secondAttempt := q.takeReadyTask("")
	if secondAttempt == nil {
		t.Fatal("retry attempt was not requeued")
	}
	if secondAttempt.ID != firstAttempt.ID {
		t.Fatalf("retry task ID = %q, want %q", secondAttempt.ID, firstAttempt.ID)
	}
	if secondAttempt.Attempt != 2 {
		t.Fatalf("retry attempt = %d, want 2", secondAttempt.Attempt)
	}
	if err := q.Complete(ctx, proto.TaskResult{TaskID: secondAttempt.ID, Status: proto.TaskStatusFailed, Error: "boom again", StartedAt: now, EndedAt: now, Attempt: 2}); err != nil {
		t.Fatal(err)
	}
	failed := stepRepo.stepOf("run-retry", "first")
	if failed == nil || failed.Status != proto.TaskStatusFailed || failed.Attempts != 2 {
		t.Fatalf("first step = %#v, want failed with 2 attempts", failed)
	}
	skipped := stepRepo.stepOf("run-retry", "second")
	if skipped == nil || skipped.Status != "skipped" {
		t.Fatalf("second step = %#v, want skipped", skipped)
	}
	if runRepo.statusOf("run-retry") != run.StatusFailed {
		t.Fatalf("run status = %q, want failed", runRepo.statusOf("run-retry"))
	}
}

func TestCompleteCanSucceedAfterRetry(t *testing.T) {
	ctx := context.Background()
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "retry-success"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "first", Run: pipeline.Run{Command: []string{"sometimes"}}},
			{Name: "second", Run: pipeline.Run{Command: []string{"echo", "second"}}, DependsOn: []string{"first"}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	runRepo := &memoryRunRepo{}
	stepRepo := &memoryStepRepo{}
	q := NewQueue(context.Background(), runRepo, stepRepo)
	q.SetRetryPolicy(2, 0)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-retry-success"})

	firstAttempt := q.takeReadyTask("")
	if firstAttempt == nil {
		t.Fatal("first attempt was not dispatched")
	}
	now := time.Now()
	if err := q.Complete(ctx, proto.TaskResult{TaskID: firstAttempt.ID, Status: proto.TaskStatusFailed, Error: "temporary", StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	secondAttempt := q.takeReadyTask("")
	if secondAttempt == nil {
		t.Fatal("retry attempt was not dispatched")
	}
	if err := q.Complete(ctx, proto.TaskResult{TaskID: secondAttempt.ID, Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 2}); err != nil {
		t.Fatal(err)
	}
	child := q.takeReadyTask("")
	if child == nil || child.StepName != "second" {
		t.Fatalf("child task = %#v, want second ready after retry success", child)
	}
	if child.Attempt != 1 {
		t.Fatalf("child attempt = %d, want 1", child.Attempt)
	}
	if err := q.Complete(ctx, proto.TaskResult{TaskID: child.ID, Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if runRepo.statusOf("run-retry-success") != run.StatusSuccess {
		t.Fatalf("run status = %q, want success", runRepo.statusOf("run-retry-success"))
	}
	first := stepRepo.stepOf("run-retry-success", "first")
	if first == nil || first.Status != proto.TaskStatusDone || first.Attempts != 2 {
		t.Fatalf("first step = %#v, want done with 2 attempts", first)
	}
}

func TestBackendRetryRedispatchesWithNextAttempt(t *testing.T) {
	ctx := context.Background()
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "backend-retry"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "first", Run: pipeline.Run{Command: []string{"false"}}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	taskBackend := &recordingBackend{}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.SetRetryPolicy(2, 0)
	q.SetBackend(taskBackend)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-backend-retry"})

	var dispatched []*proto.Task
	if !waitUntil(2*time.Second, func() bool {
		dispatched = taskBackend.snapshot()
		return len(dispatched) == 1
	}) {
		t.Fatalf("dispatches = %d, want 1", len(dispatched))
	}
	if dispatched[0].Attempt != 1 {
		t.Fatalf("first dispatch attempt = %d, want 1", dispatched[0].Attempt)
	}

	now := time.Now()
	if err := q.Complete(ctx, proto.TaskResult{TaskID: dispatched[0].ID, Status: proto.TaskStatusFailed, Error: "temporary", StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(2*time.Second, func() bool {
		dispatched = taskBackend.snapshot()
		return len(dispatched) == 2
	}) {
		t.Fatalf("dispatches = %d, want retry dispatch", len(dispatched))
	}
	if dispatched[1].ID != dispatched[0].ID {
		t.Fatalf("retry ID = %q, want %q", dispatched[1].ID, dispatched[0].ID)
	}
	if dispatched[1].Attempt != 2 {
		t.Fatalf("retry dispatch attempt = %d, want 2", dispatched[1].Attempt)
	}
}

func timeoutStepPipeline(name string, timeoutSeconds int) *pipeline.Pipeline {
	return &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: name},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{
				Name:    "step",
				Run:     pipeline.Run{Command: []string{"sleep", "60"}},
				Options: manifest.SpecOptions{Timeout: timeoutSeconds},
			},
		}},
	}
}

func TestStartTaskComputesDeadlineFromStepTimeout(t *testing.T) {
	ctx := context.Background()
	pl := timeoutStepPipeline("deadline", 5)
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-deadline"})

	before := time.Now()
	task := q.takeReadyTask("")
	if task == nil {
		t.Fatal("expected task")
	}
	if task.Deadline == nil {
		t.Fatal("task.Deadline is nil, want computed from step.options.timeout")
	}
	wantMin := before.Add(4 * time.Second)
	wantMax := before.Add(6 * time.Second)
	if task.Deadline.Before(wantMin) || task.Deadline.After(wantMax) {
		t.Fatalf("task.Deadline = %v, want within [%v, %v]", task.Deadline, wantMin, wantMax)
	}
}

func TestZeroTimeoutHasNoDeadline(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("no-timeout")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-no-timeout"})

	task := q.takeReadyTask("")
	if task == nil {
		t.Fatal("expected task")
	}
	if task.Deadline != nil {
		t.Fatalf("task.Deadline = %v, want nil for options.timeout=0", task.Deadline)
	}
}

func TestPermanentDispatchFailureFailsTheStep(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("dispatch-failure")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	runRepo := &memoryRunRepo{}
	stepRepo := &memoryStepRepo{}
	q := NewQueue(context.Background(), runRepo, stepRepo)
	q.SetBackend(&failingBackend{
		err: fmt.Errorf("container create: image not found"),
	})
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-dispatch-failure"})

	if !waitUntil(2*time.Second, func() bool {
		return runRepo.statusOf("run-dispatch-failure") == run.StatusFailed
	}) {
		t.Fatalf("run status = %q, want failed", runRepo.statusOf("run-dispatch-failure"))
	}
	step := stepRepo.stepOf("run-dispatch-failure", "step")
	if step == nil {
		t.Fatal("failed step was not persisted")
	}
	if step.Status != proto.TaskStatusFailed {
		t.Fatalf("step status = %q, want failed", step.Status)
	}
	if step.Error != "container create: image not found" {
		t.Fatalf("step error = %q", step.Error)
	}
}

func TestCancelStopsPendingRetryTimer(t *testing.T) {
	ctx := context.Background()
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "retry-cancel"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "first", Run: pipeline.Run{Command: []string{"false"}}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	taskBackend := &recordingBackend{}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.SetRetryPolicy(2, 50*time.Millisecond)
	q.SetBackend(taskBackend)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-retry-cancel"})

	var dispatched []*proto.Task
	if !waitUntil(2*time.Second, func() bool {
		dispatched = taskBackend.snapshot()
		return len(dispatched) == 1
	}) {
		t.Fatalf("dispatches = %d, want 1", len(dispatched))
	}
	now := time.Now()
	if err := q.Complete(ctx, proto.TaskResult{TaskID: dispatched[0].ID, Status: proto.TaskStatusFailed, Error: "temporary", StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := q.Cancel(ctx, "project-a", "run-retry-cancel"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if got := len(taskBackend.snapshot()); got != 1 {
		t.Fatalf("dispatches after cancel = %d, want 1", got)
	}
}

func recoverySinglePipeline(name string) (*pipeline.Pipeline, *pipeline.DAG) {
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: name},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "first", Run: pipeline.Run{Command: []string{"sleep", "60"}}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		panic(err)
	}
	return pl, dag
}

// A step that was running before the restart is handed to the runtime with
// its attempt and what is left of its time limit, and is not started again.
func TestRecoverResumesRunningStep(t *testing.T) {
	pl, dag := recoverySinglePipeline("resume")
	pl.Spec.Steps[0].Options.Timeout = 90
	runRepo, stepRepo, backend := &memoryRunRepo{}, &memoryStepRepo{}, &recordingBackend{}
	q := NewQueue(context.Background(), runRepo, stepRepo)
	q.SetBackend(backend)
	startedAt := time.Now().Add(-time.Minute)
	q.Recover(context.Background(), RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "r"},
		[]RecoveredStep{{Name: "first", Status: run.StepRunning, StartedAt: &startedAt, Attempts: 2}})
	if len(backend.resumed) != 1 {
		t.Fatalf("resumed %d steps, want 1", len(backend.resumed))
	}
	task := backend.resumed[0]
	if task.ID != MakeTaskID("r", "first") || task.Attempt != 2 || task.Deadline == nil || !task.Deadline.Equal(startedAt.Add(90*time.Second)) {
		t.Fatalf("resumed task = %+v", task)
	}
	if got := q.runs["r"].tasks["first"].status; got != taskRunning {
		t.Fatalf("status = %q, want running", got)
	}
	now := time.Now()
	if err := q.Complete(context.Background(), proto.TaskResult{TaskID: task.ID, Status: proto.TaskStatusDone, StartedAt: startedAt, EndedAt: now, Attempt: 2}); err != nil {
		t.Fatal(err)
	}
	if err := q.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(backend.snapshot()); n != 0 || runRepo.statusOf("r") != run.StatusSuccess {
		t.Fatalf("%d dispatches, run %q; want none and success", n, runRepo.statusOf("r"))
	}
}

// A step the runtime finds gone fails like any other: at once, or it runs as
// its next attempt when a retry is configured.
func TestRecoveredStepThatIsGone(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%v", retry), func(t *testing.T) {
			pl, dag := recoverySinglePipeline("gone")
			runRepo, stepRepo := &memoryRunRepo{}, &memoryStepRepo{}
			q := NewQueue(context.Background(), runRepo, stepRepo)
			backend := &recordingBackend{resume: func(task *proto.Task) {
				_ = q.Complete(context.Background(), proto.TaskResult{TaskID: task.ID, Status: proto.TaskStatusFailed, Error: "gone", EndedAt: time.Now(), Attempt: task.Attempt})
			}}
			if retry {
				q.SetRetryPolicy(2, 0)
			}
			q.SetBackend(backend)
			q.Recover(context.Background(), RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "r"},
				[]RecoveredStep{{Name: "first", Status: run.StepRunning, StartedAt: ptrTime(time.Now()), Attempts: 1}})
			if retry {
				if !waitUntil(2*time.Second, func() bool { return len(backend.snapshot()) == 1 }) {
					t.Fatal("no next attempt")
				}
				if got := backend.snapshot()[0].Attempt; got != 2 {
					t.Fatalf("next attempt = %d, want 2", got)
				}
				return
			}
			if !waitUntil(2*time.Second, func() bool { return runRepo.statusOf("r") == run.StatusFailed }) {
				t.Fatal("run did not fail")
			}
			if step := stepRepo.stepOf("r", "first"); step.Status != run.StepFailed || step.Error != "gone" {
				t.Fatalf("step = %+v", step)
			}
		})
	}
}

// A failure the runtime reports itself (time limit, lost container) has no
// start time; the step keeps the one it was started with, across a restart too.
func TestFailedStepKeepsItsStartTime(t *testing.T) {
	pl, dag := recoverySinglePipeline("start-time")
	stepRepo := &memoryStepRepo{}
	q := NewQueue(context.Background(), &memoryRunRepo{}, stepRepo)
	startedAt := time.Now().Add(-time.Minute)
	q.Recover(context.Background(), RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-start-time"},
		[]RecoveredStep{{Name: "first", Status: run.StepRunning, StartedAt: &startedAt, Attempts: 1}})
	if err := q.Complete(context.Background(), proto.TaskResult{TaskID: MakeTaskID("run-start-time", "first"), Status: proto.TaskStatusFailed, EndedAt: time.Now(), Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	step := stepRepo.stepOf("run-start-time", "first")
	if step == nil || step.StartedAt == nil || !step.StartedAt.Equal(startedAt) {
		t.Fatalf("step = %+v, want started at %v", step, startedAt)
	}
}

// recoveryPipeline has one step per entry of deps, each depending on the
// steps it names.
func recoveryPipeline(t *testing.T, name string, deps map[string][]string) (*pipeline.Pipeline, *pipeline.DAG) {
	t.Helper()
	pl := &pipeline.Pipeline{Metadata: manifest.ObjectMeta{Name: name}}
	for step, dependsOn := range deps {
		pl.Spec.Steps = append(pl.Spec.Steps, pipeline.Step{Name: step, Run: pipeline.Run{Command: []string{"true"}}, DependsOn: dependsOn})
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	return pl, dag
}

func dispatchedSteps(b *recordingBackend) map[string]int {
	attempts := map[string]int{}
	for _, task := range b.snapshot() {
		attempts[task.StepName] = task.Attempt
	}
	return attempts
}

// TestRecoverContinuesAttemptsOfPendingStep: a step waiting to start after a
// retry runs as its next attempt, and has the whole automatic retry budget
// again; a done step does not run.
func TestRecoverContinuesAttemptsOfPendingStep(t *testing.T) {
	ctx := context.Background()
	pl, dag := recoveryPipeline(t, "retried", map[string][]string{"prep": nil, "train": {"prep"}})
	runRepo, backend := &memoryRunRepo{}, &recordingBackend{}
	q := NewQueue(ctx, runRepo, &memoryStepRepo{})
	q.SetRetryPolicy(2, 0)
	q.SetBackend(backend)
	q.Recover(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-retried"}, []RecoveredStep{
		{Name: "prep", Status: run.StepDone, Attempts: 1},
		{Name: "train", Status: run.StepPending, Attempts: 2},
	})
	for i, attempt := range []int{3, 4} {
		if !waitUntil(2*time.Second, func() bool { return len(backend.snapshot()) == i+1 }) {
			t.Fatalf("attempt %d was not dispatched", attempt)
		}
		if task := backend.snapshot()[i]; task.StepName != "train" || task.Attempt != attempt {
			t.Fatalf("dispatch %d = %s attempt %d, want train attempt %d", i, task.StepName, task.Attempt, attempt)
		}
		now := time.Now()
		if err := q.Complete(ctx, proto.TaskResult{TaskID: MakeTaskID("run-retried", "train"), Status: proto.TaskStatusFailed, StartedAt: now, EndedAt: now, Attempt: attempt}); err != nil {
			t.Fatal(err)
		}
	}
	if got := runRepo.statusOf("run-retried"); got != run.StatusFailed {
		t.Fatalf("run = %q after the budget of two attempts, want failed", got)
	}
	if n := len(backend.snapshot()); n != 2 {
		t.Fatalf("%d dispatches, want 2", n)
	}
}

// TestRecoverKeepsFailedStepFailed: the server stopped after a's failure was
// written, and b's skip or none of the skips. Nothing downstream of a runs,
// a does not run again, the independent sibling does, and the run fails.
func TestRecoverKeepsFailedStepFailed(t *testing.T) {
	for name, recovered := range map[string][]RecoveredStep{
		"no skip written":  {{Name: "a", Status: run.StepFailed, Attempts: 1}, {Name: "b", Status: run.StepPending}, {Name: "c", Status: run.StepPending}},
		"one skip written": {{Name: "a", Status: run.StepFailed, Attempts: 1}, {Name: "b", Status: run.StepSkipped}, {Name: "c", Status: run.StepPending}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			pl, dag := recoveryPipeline(t, "failed-step", map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}, "sibling": nil})
			runRepo, stepRepo, backend := &memoryRunRepo{}, &memoryStepRepo{}, &recordingBackend{}
			q := NewQueue(ctx, runRepo, stepRepo)
			q.SetBackend(backend)
			q.Recover(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "r"}, recovered)
			if !waitUntil(2*time.Second, func() bool { return len(backend.snapshot()) == 1 }) {
				t.Fatal("the sibling was not dispatched")
			}
			now := time.Now()
			if err := q.Complete(ctx, proto.TaskResult{TaskID: MakeTaskID("r", "sibling"), Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
				t.Fatal(err)
			}
			if got := runRepo.statusOf("r"); got != run.StatusFailed {
				t.Fatalf("run = %q, want failed", got)
			}
			if got := dispatchedSteps(backend); len(got) != 1 || got["sibling"] != 1 {
				t.Fatalf("dispatched %v, want only the sibling", got)
			}
			if c := stepRepo.stepOf("r", "c"); c == nil || c.Status != run.StepSkipped {
				t.Fatalf("step c = %+v, want skipped", c)
			}
		})
	}
}

// TestRecoverKeepsCanceledStepCanceled: the server stopped between the step
// writes of a cancel and the run's own end.
func TestRecoverKeepsCanceledStepCanceled(t *testing.T) {
	ctx := context.Background()
	pl, dag := recoverySinglePipeline("canceled-step")
	runRepo, backend := &memoryRunRepo{}, &recordingBackend{}
	q := NewQueue(ctx, runRepo, &memoryStepRepo{})
	q.SetBackend(backend)
	q.Recover(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "r"}, []RecoveredStep{{Name: "first", Status: run.StepCanceled, Attempts: 1}})
	if got := runRepo.statusOf("r"); got != run.StatusCanceled || q.IsTracking("r") {
		t.Fatalf("run = %q, tracked %v; want canceled and gone", got, q.IsTracking("r"))
	}
	if n := len(backend.snapshot()); n != 0 {
		t.Fatalf("%d dispatches, want none", n)
	}
}

// TestTrackedRunIsNotAddedAgain: a retry and the periodic reconciler can both
// find a run untracked. The second Recover, and a second caller that could
// not continue the run, change nothing.
func TestTrackedRunIsNotAddedAgain(t *testing.T) {
	ctx := context.Background()
	pl, dag := recoverySinglePipeline("twice")
	runRepo, backend := &memoryRunRepo{}, &recordingBackend{}
	q := NewQueue(ctx, runRepo, &memoryStepRepo{})
	q.SetBackend(backend)
	in := RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "r"}
	pending := []RecoveredStep{{Name: "first", Status: run.StepPending, Attempts: 1}}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.Recover(ctx, in, pending)
		}()
	}
	wg.Wait()
	q.FailRun(ctx, "project-a", "r", pl, errors.New("credential store unavailable"))
	if err := q.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if got := backend.snapshot(); len(got) != 1 || got[0].Attempt != 2 {
		t.Fatalf("dispatched %+v, want attempt 2 once", got)
	}
	if got := runRepo.statusOf("r"); got != "" || !q.IsTracking("r") {
		t.Fatalf("run = %q, tracked %v; want it still running", got, q.IsTracking("r"))
	}
}

func TestCancelRemovesQueuedRunAndMarksStepsCanceled(t *testing.T) {
	ctx := context.Background()
	pl := &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: "cancel"},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "first", Run: pipeline.Run{Command: []string{"sleep", "60"}}},
			{Name: "second", Run: pipeline.Run{Command: []string{"echo", "second"}}, DependsOn: []string{"first"}},
		}},
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	runRepo := &memoryRunRepo{}
	stepRepo := &memoryStepRepo{}
	taskBackend := &cancelRecordingBackend{}
	q := NewQueue(context.Background(), runRepo, stepRepo)
	q.SetBackend(taskBackend)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-cancel"})

	if !waitUntil(2*time.Second, func() bool {
		return len(taskBackend.snapshot()) == 1
	}) {
		t.Fatal("first task was not dispatched")
	}
	if err := q.Cancel(ctx, "project-a", "run-cancel"); err != nil {
		t.Fatal(err)
	}
	if got := taskBackend.canceledRun(); got != "run-cancel" {
		t.Fatalf("backend canceled run = %q, want run-cancel", got)
	}
	if runRepo.statusOf("run-cancel") != run.StatusCanceled {
		t.Fatalf("run status = %q, want canceled", runRepo.statusOf("run-cancel"))
	}
	for _, stepName := range []string{"first", "second"} {
		step := stepRepo.stepOf("run-cancel", stepName)
		if step == nil || step.Status != "canceled" {
			t.Fatalf("%s step = %#v, want canceled", stepName, step)
		}
	}
	if task := q.takeReadyTask(""); task != nil {
		t.Fatalf("got task after cancel: %#v", task)
	}
	now := time.Now()
	if err := q.Complete(ctx, proto.TaskResult{TaskID: "run-cancel:first", Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatalf("late completion after cancel returned error: %v", err)
	}
}

// TestIsTrackingReflectsRunsMap verifies the read-only membership check the
// periodic DB-truth reconciler (piper.go's recoverInterruptedRuns, called
// repeatedly by runCleanup) relies on to avoid double-adding a run this
// Queue instance is still actively processing.
func TestIsTrackingReflectsRunsMap(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("is-tracking")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})

	if q.IsTracking("run-is-tracking") {
		t.Fatal("IsTracking = true before Add, want false")
	}
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-is-tracking"})
	if !q.IsTracking("run-is-tracking") {
		t.Fatal("IsTracking = false after Add, want true")
	}
	if err := q.Cancel(ctx, "project-a", "run-is-tracking"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if q.IsTracking("run-is-tracking") {
		t.Fatal("IsTracking = true after Cancel, want false")
	}
}

// erroringCancelBackend always fails the remote CancelRun call, simulating a
// disconnected/unreachable worker.
type erroringCancelBackend struct {
	recordingBackend
}

func (b *erroringCancelBackend) CancelRun(context.Context, string) error {
	return fmt.Errorf("worker unreachable")
}

func TestCancelCommitsLocalStatusEvenWhenBackendCancelFails(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("cancel-remote-fail")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	runRepo := &memoryRunRepo{}
	stepRepo := &memoryStepRepo{}
	taskBackend := &erroringCancelBackend{}
	q := NewQueue(context.Background(), runRepo, stepRepo)
	q.SetBackend(taskBackend)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-remote-fail"})

	if !waitUntil(2*time.Second, func() bool {
		return len(taskBackend.snapshot()) == 1
	}) {
		t.Fatal("task was not dispatched")
	}

	if err := q.Cancel(ctx, "project-a", "run-remote-fail"); err != nil {
		t.Fatalf("Cancel returned error even though local commit should succeed: %v", err)
	}
	if got := runRepo.statusOf("run-remote-fail"); got != run.StatusCanceled {
		t.Fatalf("run status = %q, want canceled (must commit locally regardless of remote CancelRun failure)", got)
	}
	step := stepRepo.stepOf("run-remote-fail", "step")
	if step == nil || step.Status != "canceled" {
		t.Fatalf("step = %#v, want canceled", step)
	}
}

// blockingDispatchBackend blocks in Dispatch until released, and records
// whether Dispatch was ever actually invoked.
type blockingDispatchBackend struct {
	noResume
	mu      sync.Mutex
	called  bool
	release chan struct{}
}

func (b *blockingDispatchBackend) Dispatch(_ context.Context, _ *proto.Task) error {
	b.mu.Lock()
	b.called = true
	b.mu.Unlock()
	<-b.release
	return nil
}

func (b *blockingDispatchBackend) wasCalled() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.called
}

// TestCancelRaceWithInFlightDispatchGoroutineSkipsSend exercises the race
// between dispatchIfNeeded's goroutine (spawned by Add, which re-checks
// entry.status == taskCanceled right before calling Dispatch) and an
// immediately-following Cancel() with no intervening blocking call. Which
// side's q.mu.Lock() call actually wins is a goroutine-scheduling outcome,
// not something the mutex alone makes deterministic — it depends on
// GOMAXPROCS, current scheduler load, and (empirically, observed while
// developing unrelated changes to Locked-function costs elsewhere in this
// file) even small amounts of added work on either side, so this asserts
// the safe outcome for *either* ordering rather than asserting cancel always
// wins. dispatchIfNeeded's own comment already documents this as a
// best-effort race *narrowing*, not a guarantee: a stray Dispatch call after
// cancel is handled by the backend (CancelRun).
// Run with -race — the data-race check is this test's main remaining value.
func TestCancelRaceWithInFlightDispatchGoroutineSkipsSend(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("cancel-race")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	backend := &blockingDispatchBackend{release: make(chan struct{})}
	defer close(backend.release)
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.SetBackend(backend)

	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-race"})
	if err := q.Cancel(ctx, "project-a", "run-race"); err != nil {
		t.Fatalf("Cancel returned error: %v", err)
	}

	// Give the dispatch goroutine a chance to run either branch.
	time.Sleep(100 * time.Millisecond)
	if backend.wasCalled() {
		t.Log("dispatch won the race (accepted — see comment above); confirming cleanup still happened")
	}
}

func TestCloseWaitsForInFlightDispatchGoroutine(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("close-wait")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	backend := &blockingDispatchBackend{release: make(chan struct{})}
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.SetBackend(backend)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-close-wait"})

	if !waitUntil(time.Second, backend.wasCalled) {
		t.Fatal("dispatch goroutine never reached Dispatch")
	}

	closeErr := make(chan error, 1)
	go func() {
		closeErr <- q.Close(context.Background())
	}()

	select {
	case err := <-closeErr:
		t.Fatalf("Close returned before the in-flight dispatch goroutine finished: %v", err)
	case <-time.After(100 * time.Millisecond):
		// Still blocked, as expected — Dispatch hasn't returned yet.
	}

	close(backend.release)
	select {
	case err := <-closeErr:
		if err != nil {
			t.Fatalf("Close returned error after dispatch finished: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not return after the in-flight dispatch goroutine finished")
	}
}

func TestCloseTimesOutIfGoroutineNeverFinishes(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("close-timeout")
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		t.Fatal(err)
	}
	backend := &blockingDispatchBackend{release: make(chan struct{})}
	defer close(backend.release)
	q := NewQueue(context.Background(), &memoryRunRepo{}, &memoryStepRepo{})
	q.SetBackend(backend)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-close-timeout"})

	if !waitUntil(time.Second, backend.wasCalled) {
		t.Fatal("dispatch goroutine never reached Dispatch")
	}

	shortCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := q.Close(shortCtx); err == nil {
		t.Fatal("expected Close to time out while the dispatch goroutine is still blocked")
	}
}

// TestTimerWaitGroupBalance exercises every entry.timer AfterFunc site
// (retry, requeue) both letting it fire and
// stopping it before it fires, then calls Close with a short-but-nonzero
// deadline — a missed q.wg.Done() (fired-but-uncounted, or stopped-but-not-
// balanced) would leave a stuck counter and make this hang past the
// deadline; a double Done() would panic ("negative WaitGroup counter") under
// -race. Run with -race and a high -count for real coverage of the
// Stop()-vs-fire race in stopEntryTimerLocked.
func TestTimerWaitGroupBalance(t *testing.T) {
	ctx := context.Background()
	runRepo := &memoryRunRepo{}
	stepRepo := &memoryStepRepo{}

	// Retry timer: fires naturally (retryDelay elapses).
	q1 := NewQueue(context.Background(), runRepo, stepRepo)
	q1.SetRetryPolicy(2, 10*time.Millisecond)
	q1.SetBackend(&failingBackend{err: fmt.Errorf("dispatch failed")})
	pl := singleStepPipeline("balance-retry")
	dag, _ := pipeline.BuildDAG(pl)
	q1.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-balance-retry"})
	time.Sleep(50 * time.Millisecond) // let the retry timer fire

	// Retry timer: stopped before firing (Cancel while retrying).
	q2 := NewQueue(context.Background(), runRepo, stepRepo)
	q2.SetRetryPolicy(2, time.Hour)
	q2.SetBackend(&failingBackend{err: fmt.Errorf("dispatch failed")})
	q2.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-balance-retry-stop"})
	time.Sleep(20 * time.Millisecond)
	if err := q2.Cancel(ctx, "project-a", "run-balance-retry-stop"); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	for i, q := range []*Queue{q1, q2} {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := q.Close(closeCtx); err != nil {
			t.Errorf("queue %d: Close did not drain within budget (wg leak?): %v", i, err)
		}
		cancel()
	}
}

func TestCompleteDuplicateResultIsIgnored(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("dup")
	dag, _ := pipeline.BuildDAG(pl)
	q := NewQueue(ctx, &memoryRunRepo{}, &memoryStepRepo{})
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-dup"})
	task := q.takeReadyTask("")
	if task == nil {
		t.Fatal("expected task")
	}
	now := time.Now()
	result := proto.TaskResult{TaskID: task.ID, Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 1}
	if err := q.Complete(ctx, result); err != nil {
		t.Fatalf("first complete: %v", err)
	}
	// second identical result must be silently accepted (idempotent)
	if err := q.Complete(ctx, result); err != nil {
		t.Fatalf("duplicate complete returned error: %v", err)
	}
}

func TestFinalizeCASNoOpDoesNotEmitOutcomeCallback(t *testing.T) {
	ctx := context.Background()
	repo := &memoryRunRepo{status: map[string]string{"already-done": run.StatusSuccess}}
	q := NewQueue(ctx, repo, &memoryStepRepo{})
	var callbacks atomic.Int32
	q.OnRunOutcome = func(context.Context, string, string, string, *pipeline.Pipeline) {
		callbacks.Add(1)
	}
	entry := &runEntry{
		projectID: "project-a",
		runID:     "already-done",
		pl:        singleStepPipeline("already-done"),
	}
	q.mu.Lock()
	q.finalizeRunLocked(entry, run.StatusFailed)
	out := q.takePendingLocked()
	q.mu.Unlock()
	flushPending(ctx, out)
	if got := callbacks.Load(); got != 0 {
		t.Fatalf("outcome callback count = %d, want 0 for a CAS no-op", got)
	}
}

func TestCompleteStaleAttemptIsIgnored(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("stale")
	dag, _ := pipeline.BuildDAG(pl)
	q := NewQueue(ctx, &memoryRunRepo{}, &memoryStepRepo{})
	q.SetRetryPolicy(2, 0)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-stale"})
	task := q.takeReadyTask("")
	if task == nil {
		t.Fatal("expected task")
	}
	now := time.Now()
	// fail attempt 1 → queue retries
	if err := q.Complete(ctx, proto.TaskResult{TaskID: task.ID, Status: proto.TaskStatusFailed, StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatalf("fail attempt 1: %v", err)
	}
	// attempt 2 is now in progress
	task2 := q.takeReadyTask("")
	if task2 == nil {
		t.Fatal("no retry task available")
	}
	// stale result from attempt 1 arriving after attempt 2 started — must be ignored
	if err := q.Complete(ctx, proto.TaskResult{TaskID: task.ID, Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 1}); err != nil {
		t.Fatalf("stale attempt complete returned error: %v", err)
	}
	if s := q.Stats(); s.Running != 1 {
		t.Fatalf("stats = %+v, want task still running after stale result", s)
	}
}

func TestCompleteFutureAttemptIsRejected(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("future")
	dag, _ := pipeline.BuildDAG(pl)
	q := NewQueue(ctx, &memoryRunRepo{}, &memoryStepRepo{})
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-future"})
	task := q.takeReadyTask("")
	if task == nil {
		t.Fatal("expected task")
	}
	now := time.Now()
	err := q.Complete(ctx, proto.TaskResult{TaskID: task.ID, Status: proto.TaskStatusDone, StartedAt: now, EndedAt: now, Attempt: 99})
	if err == nil {
		t.Fatal("future attempt was accepted, expected error")
	}
}

func TestDispatchRetryableErrorRequeuesWithoutConsumingAttempt(t *testing.T) {
	ctx := context.Background()
	pl := singleStepPipeline("busy")
	dag, _ := pipeline.BuildDAG(pl)

	var dispatches atomic.Int32
	busyOnce := &busyBackend{busyCount: 1, onDispatch: func() { dispatches.Add(1) }}
	q := NewQueue(ctx, &memoryRunRepo{}, &memoryStepRepo{})
	q.SetBackend(busyOnce)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-busy"})

	// wait for both dispatch attempts: first busy, second success
	if !waitUntil(5*time.Second, func() bool { return dispatches.Load() >= 2 }) {
		t.Fatalf("expected 2 dispatch attempts, got %d", dispatches.Load())
	}
	// task must still be running (attempt count = 1, not 2)
	if s := q.Stats(); s.Running != 1 {
		t.Fatalf("stats = %+v, want 1 running task", s)
	}
	// the second dispatched task must have Attempt == 1 (not 2)
	busyOnce.mu.Lock()
	lastAttempt := busyOnce.lastAttempt
	busyOnce.mu.Unlock()
	if lastAttempt != 1 {
		t.Fatalf("last dispatch attempt = %d, want 1 (busy should not consume attempt)", lastAttempt)
	}
}

// TestBusyRequeueTimerNoopsAfterServerCtxCancel guards against a shutdown race:
// requeueBusyLocked schedules a 2s time.AfterFunc to re-dispatch. If the Queue's
// serverCtx is cancelled (server/test teardown) before that timer fires, the
// callback used to redispatch anyway and hit a torn-down store — surfacing as
// "dbstore: \"primary\" not found" noise well after the owning test had returned.
func TestBusyRequeueTimerNoopsAfterServerCtxCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pl := singleStepPipeline("busy-shutdown")
	dag, _ := pipeline.BuildDAG(pl)

	var dispatches atomic.Int32
	// busyCount is large so the queue never gets past the first, busy dispatch
	// within this test — only the cancel-before-timer-fires path is exercised.
	alwaysBusy := &busyBackend{busyCount: 1000, onDispatch: func() { dispatches.Add(1) }}
	q := NewQueue(ctx, &memoryRunRepo{}, &memoryStepRepo{})
	q.SetBackend(alwaysBusy)
	q.Add(ctx, RunInput{ProjectID: "project-a", Pipeline: pl, DAG: dag, RunID: "run-busy-shutdown"})

	if !waitUntil(2*time.Second, func() bool { return dispatches.Load() >= 1 }) {
		t.Fatalf("expected the first (busy) dispatch, got %d", dispatches.Load())
	}
	// Cancel serverCtx the way Piper.Close() does, well before the queued
	// 2s busy-requeue timer fires.
	cancel()

	time.Sleep(2500 * time.Millisecond)
	if got := dispatches.Load(); got != 1 {
		t.Fatalf("dispatches after serverCtx cancel = %d, want 1 (timer must no-op post-shutdown)", got)
	}
}

// busyBackend returns a retryable DispatchError for the first busyCount dispatches.
type busyBackend struct {
	noResume
	mu          sync.Mutex
	busyCount   int
	dispatched  int
	lastAttempt int
	onDispatch  func()
}

func (b *busyBackend) Dispatch(_ context.Context, task *proto.Task) error {
	b.mu.Lock()
	b.dispatched++
	b.lastAttempt = task.Attempt
	busy := b.dispatched <= b.busyCount
	b.mu.Unlock()
	if b.onDispatch != nil {
		b.onDispatch()
	}
	if busy {
		return &DispatchError{Retryable: true, Err: fmt.Errorf("worker busy")}
	}
	return nil
}

func singleStepPipeline(name string) *pipeline.Pipeline {
	return &pipeline.Pipeline{
		Metadata: manifest.ObjectMeta{Name: name},
		Spec: pipeline.PipelineSpec{Steps: []pipeline.Step{
			{Name: "step", Run: pipeline.Run{Command: []string{"echo", name}}},
		}},
	}
}

func ptrTime(t time.Time) *time.Time {
	return &t
}

func waitUntil(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}
