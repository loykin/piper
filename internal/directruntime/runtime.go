// Package directruntime implements a driver-agnostic, in-process pipeline
// runtime shared by the Docker and baremetal direct runtime backends
// (internal/pipelinedispatch.DockerBackend/BaremetalBackend). It drives a
// internal/pipeline/pipelinedriver.Driver's Start/Wait/Stop/Recover lifecycle
// directly and reports results through an injected callback, mirroring
// internal/k8sruntime/pipeline.Runtime's shape.
package directruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/loykin/piper/internal/access"
	iagent "github.com/loykin/piper/internal/agent"
	"github.com/loykin/piper/internal/logsink"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	agentutil "github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/processlog"
	"github.com/loykin/piper/internal/proto"
)

// Config configures a Runtime. Unlike the direct K8s path (which relies on
// the Kubernetes cluster scheduler to bound concurrent Jobs and therefore
// has no admission gate at all), Docker/baremetal run directly on the Piper
// host, so Concurrency is required here.
type Config struct {
	RuntimeID   string
	Driver      pdriver.Driver
	Concurrency int
	// ResolveImage resolves the image for a task. nil when the runtime has
	// no image concept (baremetal).
	ResolveImage func(*proto.Task) (string, error)
	// PlanStep is the composed access step planner: the step's store access (written into
	// task.Access) and its input/output roots. Required.
	PlanStep  func(ctx context.Context, projectID string) (access.StepPlan, error)
	LogClient logsink.PushClient
	// ReportResult is called with the final TaskResult for each completed step.
	ReportResult func(proto.TaskResult) error
}

// trackedTask is registered (starting=true, no handle yet) before the
// potentially-slow driver.Start or Recover call, so a CancelRun arriving
// meanwhile can find and cancel it instead of finding nothing.
type trackedTask struct {
	runID    string
	handle   pdriver.Handle
	cancel   context.CancelFunc
	logs     logsink.LogSink
	starting bool
	canceled bool
}

// Runtime is a driver-agnostic in-process pipeline runtime.
type Runtime struct {
	cfg Config

	mu       sync.Mutex
	active   map[string]*trackedTask // runtimeKey → trackedTask
	inFlight int
}

// New validates cfg and constructs a Runtime. It does not construct or own
// cfg.Driver — callers (the Docker/baremetal backends) build and close it.
func New(cfg Config) (*Runtime, error) {
	if cfg.RuntimeID == "" {
		return nil, fmt.Errorf("directruntime: RuntimeID is required")
	}
	if cfg.Driver == nil {
		return nil, fmt.Errorf("directruntime: Driver is required")
	}
	if cfg.Concurrency <= 0 {
		return nil, fmt.Errorf("directruntime: Concurrency must be > 0")
	}
	if cfg.PlanStep == nil {
		return nil, fmt.Errorf("directruntime: PlanStep is required")
	}
	return &Runtime{cfg: cfg, active: make(map[string]*trackedTask)}, nil
}

// Dispatch starts a pipeline task directly via the configured driver.
func (w *Runtime) Dispatch(ctx context.Context, task *proto.Task) error {
	if task == nil {
		return fmt.Errorf("directruntime: task is required")
	}
	runtimeKey := pdriver.RuntimeKey(w.cfg.RuntimeID, task.RunID, task.StepName, task.Attempt)

	taskCtx, cancel := stepContext(context.Background(), task.Deadline)

	// Reserved atomically with the capacity check.
	w.mu.Lock()
	if w.inFlight >= w.cfg.Concurrency {
		w.mu.Unlock()
		cancel()
		return &iagent.BusyError{Reason: "runtime at capacity"}
	}
	w.reserveLocked(runtimeKey, task.RunID, cancel)
	w.mu.Unlock()

	plan, err := w.cfg.PlanStep(ctx, task.ProjectID)
	if err != nil {
		w.release(runtimeKey)
		return fmt.Errorf("plan step access: %w", err)
	}
	task.Access = plan.Access
	spec := pdriver.ExecSpec{
		RuntimeKey: runtimeKey,
		InputDir:   plan.InputDir,
		OutputDir:  plan.OutputDir,
	}
	if w.cfg.LogClient != nil {
		spec.LogSink = logsink.NewRedactingSink(logsink.NewBufferedLogSink(task.ProjectID, w.cfg.LogClient), logsink.ValuesFromEnv(task.Env))
	}
	if w.cfg.ResolveImage != nil {
		image, err := w.cfg.ResolveImage(task)
		if err != nil {
			w.release(runtimeKey)
			if spec.LogSink != nil {
				spec.LogSink.Stop()
			}
			return err
		}
		spec.Image = image
	}

	handle, err := w.cfg.Driver.Start(taskCtx, task, spec)
	if err != nil {
		w.release(runtimeKey)
		if spec.LogSink != nil {
			spec.LogSink.Stop()
		}
		return fmt.Errorf("start job: %w", err)
	}

	if w.attach(handle, spec.LogSink) {
		go w.observe(taskCtx, handle)
	}
	return nil
}

// recoverRetryEvery is how long Resume waits after the driver could not look.
var recoverRetryEvery = 5 * time.Second

// Resume takes over the step an earlier server process started for the task's
// attempt and returns at once; its result is reported like a dispatched
// one's. It counts against the capacity but is never refused: it already runs.
func (w *Runtime) Resume(task *proto.Task) {
	runtimeKey := pdriver.RuntimeKey(w.cfg.RuntimeID, task.RunID, task.StepName, task.Attempt)
	canceled, cancel := context.WithCancel(context.Background())
	w.mu.Lock()
	w.reserveLocked(runtimeKey, task.RunID, cancel)
	w.mu.Unlock()
	go func() {
		handle, err := w.cfg.Driver.Recover(context.Background(), task, runtimeKey)
		for err != nil {
			slog.Warn("directruntime: could not look for a step started before the restart, trying again", "task_id", task.ID, "err", err)
			time.Sleep(recoverRetryEvery)
			handle, err = w.cfg.Driver.Recover(context.Background(), task, runtimeKey)
		}
		if w.attach(handle, nil) {
			ctx, stop := stepContext(canceled, handle.Deadline)
			defer stop()
			w.observe(ctx, handle)
		}
	}()
}

// reserveLocked takes a capacity slot and registers the step before it has a
// handle. Must be called with w.mu held.
func (w *Runtime) reserveLocked(runtimeKey, runID string, cancel context.CancelFunc) {
	w.inFlight++
	w.active[runtimeKey] = &trackedTask{runID: runID, cancel: cancel, starting: true}
}

// release undoes reserveLocked once the step is over or did not start.
func (w *Runtime) release(runtimeKey string) *trackedTask {
	w.mu.Lock()
	tracked := w.active[runtimeKey]
	delete(w.active, runtimeKey)
	w.inFlight--
	w.mu.Unlock()
	tracked.cancel()
	return tracked
}

// attach gives the reserved step its handle. When CancelRun came first, it
// stops the step instead and returns false.
func (w *Runtime) attach(handle pdriver.Handle, logs logsink.LogSink) bool {
	w.mu.Lock()
	tracked := w.active[handle.RuntimeKey]
	if !tracked.canceled {
		tracked.handle, tracked.logs, tracked.starting = handle, logs, false
		w.mu.Unlock()
		return true
	}
	w.mu.Unlock()
	w.release(handle.RuntimeKey)
	_ = w.cfg.Driver.Stop(context.Background(), handle, 10*time.Second)
	removeLog(handle)
	if logs != nil {
		logs.Stop()
	}
	return false
}

// stepContext ends at the step's deadline, or when the step is canceled. It is
// not tied to the server: a step may run on after the server stops.
func stepContext(parent context.Context, deadline *time.Time) (context.Context, context.CancelFunc) {
	if deadline == nil {
		return context.WithCancel(parent)
	}
	return context.WithDeadline(parent, *deadline)
}

// CancelRun stops all active jobs for the given run. Unlike the direct K8s
// path (whose CancelRun additionally scans the cluster by namespace via
// pdriver.RunStopper, catching Jobs not yet tracked in runtime memory),
// neither dockerdriver.Driver nor baremetaldriver.Driver implements
// RunStopper, so this only covers tasks tracked in memory. The queue resumes
// a run's running steps in the same step that starts to track the run, so a
// restart-then-cancel sequence is still covered.
func (w *Runtime) CancelRun(_ context.Context, runID string) error {
	if runID == "" {
		return nil
	}
	w.mu.Lock()
	var toStop []trackedTask
	for _, tt := range w.active {
		if tt.runID != runID {
			continue
		}
		tt.cancel()
		if tt.starting {
			tt.canceled = true
			continue
		}
		toStop = append(toStop, *tt)
	}
	w.mu.Unlock()

	var errs []error
	for _, tt := range toStop {
		if err := w.cfg.Driver.Stop(context.Background(), tt.handle, 10*time.Second); err != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", tt.runID, err))
		}
	}
	return errors.Join(errs...)
}

// observe waits for the step to end, stopping it at its deadline, and reports
// its result. The report comes last: the queue may start the next attempt at
// once, so by then the command has stopped and its capacity slot is free.
func (w *Runtime) observe(ctx context.Context, handle pdriver.Handle) {
	drainLog := w.followLog(handle)
	exit, err := w.cfg.Driver.Wait(ctx, handle)
	if errors.Is(err, context.DeadlineExceeded) {
		if err := w.cfg.Driver.Stop(context.Background(), handle, 10*time.Second); err != nil {
			slog.Warn("directruntime: stop at deadline failed", "task_id", handle.TaskID, "err", err)
		}
		exit, err = pdriver.Exit{InfraFailure: errors.New("task execution timeout")}, nil
	}
	drainLog()
	defer removeLog(handle)

	if logs := w.release(handle.RuntimeKey).logs; logs != nil {
		defer logs.Stop()
	}

	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("directruntime: wait failed", "task_id", handle.TaskID, "err", err)
		}
		return
	}

	if w.cfg.ReportResult == nil {
		return
	}
	result := w.buildResult(handle, exit)
	if err := w.cfg.ReportResult(result); err != nil {
		slog.Warn("directruntime: report result failed", "task_id", handle.TaskID, "err", err)
	}
}

// followLog stores the lines of the step's log file until the returned stop,
// which returns once the file is read to its end. The read offset is kept next
// to the file, so after a restart following continues where it was.
func (w *Runtime) followLog(handle pdriver.Handle) (stop func()) {
	if handle.LogPath == "" || w.cfg.LogClient == nil {
		return func() {}
	}
	stop, err := processlog.Follow(handle.LogPath, readLogOffset(handle), func(lines []string, offset int64) error {
		batch := logsink.LogBatch{ProjectID: handle.ProjectID, RunID: handle.RunID, StepName: handle.StepName}
		for _, line := range lines {
			batch.Lines = append(batch.Lines, agentutil.ParseLogLine(line))
		}
		if err := w.cfg.LogClient.SendPush(iagent.MethodLogAppend, batch); err != nil {
			return err
		}
		if err := writeLogOffset(handle, offset); err != nil {
			slog.Warn("directruntime: keep log offset failed", "task_id", handle.TaskID, "err", err)
		}
		return nil
	})
	if err != nil {
		slog.Warn("directruntime: cannot follow step log", "task_id", handle.TaskID, "err", err)
		return func() {}
	}
	return stop
}

func logOffsetPath(handle pdriver.Handle) string { return handle.LogPath + ".offset" }

// readLogOffset is 0 for a step whose log has not been read yet.
func readLogOffset(handle pdriver.Handle) int64 {
	data, _ := os.ReadFile(logOffsetPath(handle))
	offset, _ := strconv.ParseInt(string(data), 10, 64)
	return offset
}

func writeLogOffset(handle pdriver.Handle, offset int64) error {
	tmp := logOffsetPath(handle) + ".tmp"
	if err := os.WriteFile(tmp, strconv.AppendInt(nil, offset, 10), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, logOffsetPath(handle))
}

func removeLog(handle pdriver.Handle) {
	if handle.LogPath != "" {
		_ = os.Remove(handle.LogPath)
		_ = os.Remove(logOffsetPath(handle))
	}
}

// buildResult uses exit.Result when the driver parsed it (docker) and
// otherwise reads exit.ResultPath (baremetal), unlike K8s which always parses
// the result itself (see internal/k8sruntime/pipeline's buildResult).
func (w *Runtime) buildResult(handle pdriver.Handle, exit pdriver.Exit) proto.TaskResult {
	if exit.Result != nil {
		return *exit.Result
	}

	if exit.InfraFailure != nil {
		return proto.TaskResult{
			TaskID:    handle.TaskID,
			Status:    proto.TaskStatusFailed,
			Error:     exit.InfraFailure.Error(),
			StartedAt: time.Now(),
			EndedAt:   time.Now(),
			Attempt:   handle.Attempt,
		}
	}

	if exit.ResultPath != "" {
		if data, err := os.ReadFile(exit.ResultPath); err == nil {
			if r, err := agentutil.ReadAgentResult(data); err == nil {
				return r
			}
		}
	}

	return proto.TaskResult{
		TaskID:  handle.TaskID,
		Status:  proto.TaskStatusFailed,
		Error:   "result unavailable after job completion",
		EndedAt: time.Now(),
		Attempt: handle.Attempt,
	}
}
