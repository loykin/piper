package directruntime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loykin/piper/internal/access"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/workloadlog"
)

// fakeDriver is a pdriver.Driver test double.
type fakeDriver struct {
	mu       sync.Mutex
	stopErrs map[string]error

	startFn   func(ctx context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error)
	waitFn    func(ctx context.Context, handle pdriver.Handle) (pdriver.Exit, error)
	stopFn    func(ctx context.Context, handle pdriver.Handle) error
	recoverFn func(task *proto.Task, runtimeKey string) (pdriver.Handle, error)

	stopCalls []pdriver.Handle
}

func (d *fakeDriver) Start(ctx context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
	if d.startFn != nil {
		return d.startFn(ctx, task, spec)
	}
	return pdriver.Handle{}, fmt.Errorf("not implemented")
}

func (d *fakeDriver) Wait(ctx context.Context, handle pdriver.Handle) (pdriver.Exit, error) {
	if d.waitFn != nil {
		return d.waitFn(ctx, handle)
	}
	return pdriver.Exit{}, fmt.Errorf("not implemented")
}

func (d *fakeDriver) Stop(ctx context.Context, handle pdriver.Handle, _ time.Duration) error {
	d.mu.Lock()
	d.stopCalls = append(d.stopCalls, handle)
	stopFn := d.stopFn
	err := d.stopErrs[handle.RuntimeKey]
	d.mu.Unlock()
	if stopFn != nil {
		return stopFn(ctx, handle)
	}
	return err
}

func (d *fakeDriver) Logs(context.Context, proto.StepAttempt, string, string, bool, func(workloadlog.Line) error) error {
	return nil
}

func (d *fakeDriver) stopCallCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.stopCalls)
}

func (d *fakeDriver) Recover(_ context.Context, task *proto.Task, runtimeKey string) (pdriver.Handle, error) {
	return d.recoverFn(task, runtimeKey)
}

func newTestRuntime(t *testing.T, driver pdriver.Driver, concurrency int) *Runtime {
	t.Helper()
	w, err := New(Config{
		RuntimeID:   "test-worker",
		Driver:      driver,
		Concurrency: concurrency,
		PrepareStep: func(context.Context, *proto.Task) (access.StepPlan, error) {
			return access.StepPlan{Access: access.Access{StorageURL: "file:///store"}, InputDir: "/work", OutputDir: "/work"}, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return w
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

func TestNewRequiresConcurrencyAndPrepareStep(t *testing.T) {
	if _, err := New(Config{RuntimeID: "w", Driver: &fakeDriver{}}); err == nil {
		t.Fatal("expected error when Concurrency is unset")
	}
	if _, err := New(Config{RuntimeID: "w", Driver: &fakeDriver{}, Concurrency: 1}); err == nil {
		t.Fatal("expected error when PrepareStep is unset")
	}
}

func (w *Runtime) idle() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.inFlight == 0 && len(w.active) == 0
}

// A step that is slow to start (an image pull) holds up neither another step
// nor a cancel, and it counts against the capacity.
func TestSlowStartHoldsUpNothingElse(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 2)
	driver := &fakeDriver{
		startFn: func(_ context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
			started <- task.RunID
			<-release
			return pdriver.TaskHandle(task, spec.RuntimeKey), nil
		},
		waitFn: func(ctx context.Context, _ pdriver.Handle) (pdriver.Exit, error) {
			<-ctx.Done()
			return pdriver.Exit{}, ctx.Err()
		},
	}
	w := newTestRuntime(t, driver, 2)
	for _, run := range []string{"run-1", "run-2"} {
		if err := w.Dispatch(&proto.Task{ID: run + ":a", RunID: run, StepName: "a", Attempt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("a slow start held up another step")
		}
	}
	if err := w.Dispatch(&proto.Task{ID: "run-3:a", RunID: "run-3", StepName: "a", Attempt: 1}); err == nil {
		t.Fatal("Dispatch took a step beyond the capacity")
	}
	if err := w.CancelRun(context.Background(), "run-other"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := w.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close = %v, want it to wait for the starting steps", err)
	}
	close(release)
	if err := w.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.idle() {
		t.Fatal("Close ended the started steps")
	}
	for _, run := range []string{"run-1", "run-2"} {
		if err := w.CancelRun(context.Background(), run); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStartFailureIsReported(t *testing.T) {
	past := time.Now().Add(-time.Second)
	for want, deadline := range map[string]*time.Time{"start job: no image": nil, "task execution timeout": &past} {
		w := newTestRuntime(t, &fakeDriver{
			startFn: func(context.Context, *proto.Task, pdriver.ExecSpec) (pdriver.Handle, error) {
				return pdriver.Handle{}, errors.New("no image")
			},
		}, 1)
		var got []proto.TaskResult
		w.cfg.ReportResult = func(result proto.TaskResult) error {
			if !w.idle() {
				t.Error("reported before the slot was free")
			}
			got = append(got, result)
			return nil
		}
		if err := w.Dispatch(&proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 2, Deadline: deadline}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].TaskID != "run-1:a" || got[0].Attempt != 2 || got[0].Status != proto.TaskStatusFailed || got[0].Error != want {
			t.Fatalf("results = %+v, want failed with %q", got, want)
		}
	}
}

// A cancel during the start interrupts it. The driver then stops the step, or what the
// interrupted start left of it. Nothing is reported either way.
func TestCancelDuringStart(t *testing.T) {
	for _, startsAnyway := range []bool{false, true} {
		t.Run(fmt.Sprintf("startsAnyway=%v", startsAnyway), func(t *testing.T) {
			driver := &fakeDriver{
				startFn: func(ctx context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
					<-ctx.Done()
					if startsAnyway {
						return pdriver.TaskHandle(task, spec.RuntimeKey), nil
					}
					return pdriver.Handle{}, ctx.Err()
				},
			}
			w := newTestRuntime(t, driver, 1)
			w.cfg.ReportResult = func(result proto.TaskResult) error {
				t.Errorf("reported %+v", result)
				return nil
			}
			if err := w.Dispatch(&proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 1}); err != nil {
				t.Fatal(err)
			}
			if err := w.CancelRun(context.Background(), "run-1"); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := driver.stopCallCount(); got != 1 || !w.idle() {
				t.Fatalf("stops = %d, want 1; idle = %v", got, w.idle())
			}
		})
	}
}

func TestCancelRunJoinsDriverStopErrors(t *testing.T) {
	driver := &fakeDriver{stopErrs: map[string]error{
		"key-a": fmt.Errorf("stop key-a failed"),
		"key-b": nil,
	}}
	w := &Runtime{
		cfg: Config{Driver: driver},
		active: map[string]*trackedTask{
			"key-a": {runID: "run-1", handle: pdriver.Handle{RuntimeKey: "key-a", RunID: "run-1"}, cancel: func() {}},
			"key-b": {runID: "run-1", handle: pdriver.Handle{RuntimeKey: "key-b", RunID: "run-1"}, cancel: func() {}},
			"key-c": {runID: "run-other", handle: pdriver.Handle{RuntimeKey: "key-c", RunID: "run-other"}, cancel: func() {}},
		},
	}

	err := w.CancelRun(context.Background(), "run-1")
	if err == nil {
		t.Fatal("expected CancelRun to return the driver.Stop error, got nil")
	}

	w.mu.Lock()
	_, stillActiveOther := w.active["key-c"]
	w.mu.Unlock()
	if !stillActiveOther {
		t.Fatal("CancelRun must not touch tracked tasks for other runs")
	}
}

// A resumed step is over the capacity but runs on, and its result is reported.
func TestResumeReportsResult(t *testing.T) {
	release := make(chan struct{})
	driver := &fakeDriver{
		recoverFn: func(task *proto.Task, key string) (pdriver.Handle, error) {
			return pdriver.TaskHandle(task, key), nil
		},
		waitFn: func(_ context.Context, handle pdriver.Handle) (pdriver.Exit, error) {
			<-release
			return pdriver.Exit{Result: &proto.TaskResult{TaskID: handle.TaskID, Status: proto.TaskStatusDone, Attempt: handle.Attempt}}, nil
		},
	}
	w := newTestRuntime(t, driver, 1)
	reported := make(chan proto.TaskResult, 2)
	w.cfg.ReportResult = func(result proto.TaskResult) error { reported <- result; return nil }
	w.Resume(&proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 2})
	w.Resume(&proto.Task{ID: "run-1:b", RunID: "run-1", StepName: "b", Attempt: 2})
	if err := w.Dispatch(&proto.Task{ID: "run-2:a", RunID: "run-2", StepName: "a", Attempt: 1}); err == nil {
		t.Fatal("Dispatch took a step beyond the capacity")
	}
	close(release)
	for range 2 {
		select {
		case got := <-reported:
			if got.Status != proto.TaskStatusDone || got.Attempt != 2 {
				t.Fatalf("result = %+v", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("result was not reported")
		}
	}
}

// While the driver cannot look, the step stays tracked and nothing is
// reported. A cancel in that time stops what is found afterwards.
func TestCancelWhileResumeCannotLook(t *testing.T) {
	defer func(d time.Duration) { askAgainEvery = d }(askAgainEvery)
	askAgainEvery = time.Millisecond
	var reachable atomic.Bool
	var looked atomic.Int32
	driver := &fakeDriver{recoverFn: func(task *proto.Task, key string) (pdriver.Handle, error) {
		looked.Add(1)
		if !reachable.Load() {
			return pdriver.Handle{}, errors.New("daemon unreachable")
		}
		return pdriver.TaskHandle(task, key), nil
	}}
	w := newTestRuntime(t, driver, 1)
	w.cfg.ReportResult = func(result proto.TaskResult) error {
		t.Errorf("reported %+v", result)
		return nil
	}
	w.Resume(&proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 1})
	if !waitUntil(2*time.Second, func() bool { return looked.Load() > 2 }) {
		t.Fatal("the driver was not asked again")
	}
	if err := w.CancelRun(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	reachable.Store(true)
	if !waitUntil(2*time.Second, func() bool { return driver.stopCallCount() == 1 }) {
		t.Fatal("the canceled step was not stopped")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inFlight != 0 || len(w.active) != 0 {
		t.Fatalf("inFlight = %d, active = %d, want none", w.inFlight, len(w.active))
	}
}

// The queue may start the next attempt from inside the report, so by then the
// command must be stopped and its slot free. A recovered step keeps its limit.
func TestDeadlineStopsStepBeforeReportingIt(t *testing.T) {
	for _, recovered := range []bool{false, true} {
		t.Run(fmt.Sprintf("recovered=%v", recovered), func(t *testing.T) {
			deadline := time.Now().Add(100 * time.Millisecond)
			var stopped atomic.Bool
			driver := &fakeDriver{
				startFn: func(_ context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
					return pdriver.Handle{RuntimeKey: spec.RuntimeKey, TaskID: task.ID, RunID: task.RunID, Attempt: task.Attempt, Deadline: task.Deadline}, nil
				},
				waitFn: func(ctx context.Context, _ pdriver.Handle) (pdriver.Exit, error) {
					<-ctx.Done()
					return pdriver.Exit{}, ctx.Err()
				},
				stopFn: func(context.Context, pdriver.Handle) error {
					time.Sleep(50 * time.Millisecond)
					stopped.Store(true)
					return nil
				},
				recoverFn: func(task *proto.Task, key string) (pdriver.Handle, error) {
					handle := pdriver.TaskHandle(task, key)
					handle.Deadline = task.Deadline
					return handle, nil
				},
			}
			w := newTestRuntime(t, driver, 1)
			var reports atomic.Int32
			reported := make(chan error, 1)
			w.cfg.ReportResult = func(result proto.TaskResult) error {
				reports.Add(1)
				if !stopped.Load() || time.Now().Before(deadline) {
					t.Error("reported before the deadline had stopped the command")
				}
				if result.TaskID != "run-1:a" || result.Attempt != 1 || result.Status != proto.TaskStatusFailed || result.Error != "task execution timeout" {
					t.Errorf("result = %+v", result)
				}
				reported <- w.Dispatch(&proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 2})
				return nil
			}
			ctx := context.Background()
			task := &proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 1, Deadline: &deadline}
			if recovered {
				w.Resume(task)
			} else if err := w.Dispatch(task); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-reported:
				if err != nil {
					t.Fatalf("next attempt was not accepted: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timeout was not reported")
			}
			// Canceling the second attempt reports nothing.
			if err := w.CancelRun(ctx, "run-1"); err != nil {
				t.Fatal(err)
			}
			if !waitUntil(2*time.Second, func() bool {
				w.mu.Lock()
				defer w.mu.Unlock()
				return w.inFlight == 0
			}) {
				t.Fatal("slot of the canceled attempt was not freed")
			}
			if got := reports.Load(); got != 1 {
				t.Fatalf("reports = %d, want 1", got)
			}
		})
	}
}

// A driver that cannot stop a step has not: until it can, the step is not reported,
// so that no next attempt runs beside it, whichever way it came to its end.
func TestStepThatCannotBeStoppedIsNotOver(t *testing.T) {
	defer func(d time.Duration) { askAgainEvery = d }(askAgainEvery)
	askAgainEvery = time.Millisecond
	deadline := time.Now().Add(20 * time.Millisecond)
	for name, driver := range map[string]*fakeDriver{
		"task execution timeout": {startFn: func(_ context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
			return pdriver.TaskHandle(task, spec.RuntimeKey), nil
		}, waitFn: func(ctx context.Context, _ pdriver.Handle) (pdriver.Exit, error) {
			<-ctx.Done()
			return pdriver.Exit{}, ctx.Err()
		}},
		"start job: connection reset": {startFn: func(context.Context, *proto.Task, pdriver.ExecSpec) (pdriver.Handle, error) {
			return pdriver.Handle{}, errors.New("connection reset")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var reachable atomic.Bool
			driver.stopFn = func(context.Context, pdriver.Handle) error {
				if !reachable.Load() {
					return errors.New("daemon unreachable")
				}
				return nil
			}
			w := newTestRuntime(t, driver, 1)
			reported := make(chan proto.TaskResult, 1)
			w.cfg.ReportResult = func(r proto.TaskResult) error { reported <- r; return nil }
			task := &proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 1}
			if name == "task execution timeout" {
				task.Deadline = &deadline
			}
			if err := w.Dispatch(task); err != nil {
				t.Fatal(err)
			}
			if !waitUntil(2*time.Second, func() bool { return driver.stopCallCount() > 2 }) {
				t.Fatal("the driver was not asked again")
			}
			if len(reported) != 0 || w.idle() {
				t.Fatal("reported or freed while it may still run")
			}
			reachable.Store(true)
			select {
			case r := <-reported:
				if r.Error != name {
					t.Fatalf("error = %q", r.Error)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("not reported after it was stopped")
			}
		})
	}
}
