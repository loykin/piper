// Package directruntime implements a driver-agnostic, in-process pipeline
// runtime shared by the Docker and baremetal direct runtime backends
// (internal/pipelinedispatch.DockerBackend/BaremetalBackend). It has no gRPC
// tunnel and no lease renewal over a tunnel: it drives a
// internal/pipeline/pipelinedriver.Driver's Start/Wait/Stop/Recover lifecycle
// directly and reports results/leases through injected callbacks, mirroring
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
	// RenewLeases pushes active task IDs for lease renewal. May be nil.
	RenewLeases func(taskIDs []string) error
}

// trackedTask is registered (starting=true, no handle yet) atomically with
// the capacity reservation,
// before the potentially-slow driver.Start call, so a CancelRun arriving
// mid-Start can find and cancel it instead of finding nothing.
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
	draining bool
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

	taskCtx, cancel := stepContext(task.Deadline)

	// Reserve capacity and a "starting" placeholder atomically with the
	// capacity check, before the potentially-slow driver.Start call below —
	// this closes a race between CancelRun and a slow driver.Start.
	w.mu.Lock()
	if w.draining {
		w.mu.Unlock()
		cancel()
		return &iagent.BusyError{Reason: "runtime draining"}
	}
	if w.inFlight >= w.cfg.Concurrency {
		w.mu.Unlock()
		cancel()
		return &iagent.BusyError{Reason: "runtime at capacity"}
	}
	w.inFlight++
	w.active[runtimeKey] = &trackedTask{runID: task.RunID, cancel: cancel, starting: true}
	w.mu.Unlock()

	rollback := func() {
		cancel()
		w.mu.Lock()
		delete(w.active, runtimeKey)
		w.inFlight--
		w.mu.Unlock()
	}

	plan, err := w.cfg.PlanStep(ctx, task.ProjectID)
	if err != nil {
		rollback()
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
			rollback()
			if spec.LogSink != nil {
				spec.LogSink.Stop()
			}
			return err
		}
		spec.Image = image
	}

	handle, err := w.cfg.Driver.Start(taskCtx, task, spec)
	if err != nil {
		rollback()
		if spec.LogSink != nil {
			spec.LogSink.Stop()
		}
		return fmt.Errorf("start job: %w", err)
	}

	w.mu.Lock()
	tt, stillTracked := w.active[runtimeKey]
	canceledMidStart := !stillTracked || tt.canceled
	if canceledMidStart {
		// CancelRun marked this "starting" entry canceled (or, defensively,
		// it's altogether missing) while Start was in flight. Stop what was
		// just started instead of publishing it as active.
		delete(w.active, runtimeKey)
		w.inFlight--
		w.mu.Unlock()
		_ = w.cfg.Driver.Stop(context.Background(), handle, 10*time.Second)
		removeLog(handle)
		if spec.LogSink != nil {
			spec.LogSink.Stop()
		}
		return nil
	}
	tt.handle = handle
	tt.logs = spec.LogSink
	tt.starting = false
	w.mu.Unlock()

	go w.observe(taskCtx, handle)
	return nil
}

// stepContext ends at the step's deadline, or when the step is canceled. It is
// not tied to the server: a step may run on after the server stops.
func stepContext(deadline *time.Time) (context.Context, context.CancelFunc) {
	if deadline == nil {
		return context.WithCancel(context.Background())
	}
	return context.WithDeadline(context.Background(), *deadline)
}

// CancelRun stops all active jobs for the given run. Unlike the direct K8s
// path (whose CancelRun additionally scans the cluster by namespace via
// pdriver.RunStopper, catching Jobs not yet tracked in runtime memory),
// neither dockerdriver.Driver nor baremetaldriver.Driver implements
// RunStopper, so this only covers tasks already tracked in memory. Observe's
// startup Recover() call re-populates that map from persisted state before
// any new dispatch, so a restart-then-cancel sequence is still covered.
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

	w.mu.Lock()
	tracked := w.active[handle.RuntimeKey]
	delete(w.active, handle.RuntimeKey)
	w.inFlight--
	w.mu.Unlock()
	if tracked != nil {
		tracked.cancel()
		if tracked.logs != nil {
			defer tracked.logs.Stop()
		}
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
		r := *exit.Result
		r.RuntimeID = w.cfg.RuntimeID
		return r
	}

	if exit.InfraFailure != nil {
		return proto.TaskResult{
			TaskID:    handle.TaskID,
			RuntimeID: w.cfg.RuntimeID,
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
				r.RuntimeID = w.cfg.RuntimeID
				return r
			}
		}
	}

	return proto.TaskResult{
		TaskID:    handle.TaskID,
		RuntimeID: w.cfg.RuntimeID,
		Status:    proto.TaskStatusFailed,
		Error:     "result unavailable after job completion",
		EndedAt:   time.Now(),
		Attempt:   handle.Attempt,
	}
}

// Observe recovers state from a previous process, re-registers any
// still-running handles, and blocks running lease renewal until ctx is
// canceled. Unlike internal/k8sruntime/pipeline.Runtime.Observe, it never
// calls a driver Observable reconcile loop: neither dockerdriver.Driver nor
// baremetaldriver.Driver implements pdriver.Observable — both Wait() calls
// block synchronously on the real process/container (confirmed by the
// driver contract tests, docs/playbooks/backend/runtime-drivers.md), so there is nothing to poll.
func (w *Runtime) Observe(ctx context.Context) {
	handles, err := w.cfg.Driver.Recover(ctx)
	if err != nil {
		slog.Warn("directruntime: recover failed", "err", err)
	}
	for _, h := range handles {
		taskCtx, cancel := stepContext(h.Deadline)
		w.mu.Lock()
		w.active[h.RuntimeKey] = &trackedTask{runID: h.RunID, handle: h, cancel: cancel}
		w.inFlight++
		w.mu.Unlock()
		go w.observe(taskCtx, h)
	}
	if len(handles) > 0 {
		slog.Info("directruntime: recovered jobs", "count", len(handles))
	}

	w.leaseLoop(ctx)
}

func (w *Runtime) leaseLoop(ctx context.Context) {
	if w.cfg.RenewLeases == nil {
		<-ctx.Done()
		return
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.mu.Lock()
			ids := make([]string, 0, len(w.active))
			for _, tt := range w.active {
				ids = append(ids, tt.handle.TaskID)
			}
			w.mu.Unlock()
			if len(ids) > 0 {
				_ = w.cfg.RenewLeases(ids)
			}
		}
	}
}
