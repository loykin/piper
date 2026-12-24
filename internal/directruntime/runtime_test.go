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
	iagent "github.com/loykin/piper/internal/agent"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/proto"
)

// fakeDriver mirrors internal/pipeline/worker's white-box test double for the
// same pdriver.Driver interface, plus a recoverFn hook for Resume.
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
		PlanStep: func(context.Context, string) (access.StepPlan, error) {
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

func TestNewRequiresConcurrencyAndPlanStep(t *testing.T) {
	if _, err := New(Config{RuntimeID: "w", Driver: &fakeDriver{}}); err == nil {
		t.Fatal("expected error when Concurrency is unset")
	}
	if _, err := New(Config{RuntimeID: "w", Driver: &fakeDriver{}, Concurrency: 1}); err == nil {
		t.Fatal("expected error when PlanStep is unset")
	}
}

func TestDispatchReservesCapacityAtomicallyUnderConcurrency(t *testing.T) {
	release := make(chan struct{})
	var startCount atomic.Int32
	driver := &fakeDriver{
		startFn: func(_ context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
			startCount.Add(1)
			<-release
			return pdriver.Handle{RuntimeKey: spec.RuntimeKey, RunID: task.RunID}, nil
		},
		waitFn: func(ctx context.Context, _ pdriver.Handle) (pdriver.Exit, error) {
			<-ctx.Done()
			return pdriver.Exit{}, ctx.Err()
		},
	}
	w := newTestRuntime(t, driver, 1)

	task1 := &proto.Task{ProjectID: "p", RunID: "run-1", StepName: "a", Attempt: 1}
	task2 := &proto.Task{ProjectID: "p", RunID: "run-2", StepName: "b", Attempt: 1}

	var wg sync.WaitGroup
	results := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); results[0] = w.Dispatch(context.Background(), task1) }()
	go func() { defer wg.Done(); results[1] = w.Dispatch(context.Background(), task2) }()

	time.Sleep(150 * time.Millisecond)
	close(release)
	wg.Wait()

	busyCount, okCount := 0, 0
	for _, err := range results {
		var busy *iagent.BusyError
		switch {
		case err == nil:
			okCount++
		case errors.As(err, &busy):
			busyCount++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if okCount != 1 || busyCount != 1 {
		t.Fatalf("okCount=%d busyCount=%d, want exactly one ok and one busy", okCount, busyCount)
	}
	if got := startCount.Load(); got != 1 {
		t.Fatalf("driver.Start called %d times, want exactly 1 (capacity=1 must not be exceeded)", got)
	}

	w.mu.Lock()
	for _, tt := range w.active {
		tt.cancel()
	}
	w.mu.Unlock()
}

func TestDispatchDecrementsInFlightOnStartFailure(t *testing.T) {
	driver := &fakeDriver{
		startFn: func(context.Context, *proto.Task, pdriver.ExecSpec) (pdriver.Handle, error) {
			return pdriver.Handle{}, errors.New("start failed")
		},
	}
	w := newTestRuntime(t, driver, 4)
	task := &proto.Task{ProjectID: "p", RunID: "run-1", StepName: "a", Attempt: 1}

	if err := w.Dispatch(context.Background(), task); err == nil {
		t.Fatal("expected Dispatch to return the Start error")
	}

	w.mu.Lock()
	inFlight := w.inFlight
	activeCount := len(w.active)
	w.mu.Unlock()
	if inFlight != 0 {
		t.Fatalf("inFlight = %d, want 0 after Start failure", inFlight)
	}
	if activeCount != 0 {
		t.Fatalf("active entries = %d, want 0 after Start failure", activeCount)
	}
}

func TestCancelDuringStartInterruptsBeforeHandleRegistered(t *testing.T) {
	startEntered := make(chan struct{})
	driver := &fakeDriver{
		startFn: func(ctx context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
			close(startEntered)
			<-ctx.Done()
			return pdriver.Handle{}, ctx.Err()
		},
	}
	w := newTestRuntime(t, driver, 4)
	task := &proto.Task{ProjectID: "p", RunID: "run-1", StepName: "a", Attempt: 1}

	dispatchDone := make(chan error, 1)
	go func() { dispatchDone <- w.Dispatch(context.Background(), task) }()

	select {
	case <-startEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("driver.Start was never called")
	}

	if err := w.CancelRun(context.Background(), "run-1"); err != nil {
		t.Fatalf("CancelRun during Start returned error: %v", err)
	}

	select {
	case <-dispatchDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Dispatch did not return after CancelRun interrupted Start")
	}

	w.mu.Lock()
	activeCount := len(w.active)
	inFlight := w.inFlight
	w.mu.Unlock()
	if activeCount != 0 {
		t.Fatalf("active entries = %d, want 0 after canceled mid-start", activeCount)
	}
	if inFlight != 0 {
		t.Fatalf("inFlight = %d, want 0 after canceled mid-start", inFlight)
	}
	if got := driver.stopCallCount(); got != 0 {
		t.Fatalf("driver.Stop call count = %d, want 0 (nothing to stop before Start returned)", got)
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
	var busy *iagent.BusyError
	if err := w.Dispatch(context.Background(), &proto.Task{ID: "run-2:a", RunID: "run-2", StepName: "a", Attempt: 1}); !errors.As(err, &busy) {
		t.Fatalf("Dispatch = %v, want busy", err)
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
	defer func(d time.Duration) { recoverRetryEvery = d }(recoverRetryEvery)
	recoverRetryEvery = time.Millisecond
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
				reported <- w.Dispatch(context.Background(), &proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 2})
				return nil
			}
			ctx := context.Background()
			task := &proto.Task{ID: "run-1:a", RunID: "run-1", StepName: "a", Attempt: 1, Deadline: &deadline}
			if recovered {
				w.Resume(task)
			} else if err := w.Dispatch(ctx, task); err != nil {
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
