package pipeline

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/logsink"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	k8sdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver/k8s"
	"github.com/loykin/piper/internal/proto"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// K8sConfig holds Kubernetes-specific driver and placement options.
type K8sConfig struct {
	Client               kubernetes.Interface
	Namespaces           []string // allowed namespaces (policy check)
	AgentImage           string   // piper binary image used in init containers
	AgentImagePullPolicy string
	TTLAfterFinished     *int32
}

// Config holds K8s pipeline runtime configuration grouped by layer.
type Config struct {
	RuntimeID string
	// Context owns locally-dispatched observers. When nil, Background is used
	// for compatibility with tests that do not set one.
	Context context.Context
	// PlanStep is the composed access step planner: the step's store access (written into
	// task.Access, delivered in the per-task Secret) and its roots. Required.
	PlanStep func(ctx context.Context, projectID string) (access.StepPlan, error)
	K8s      K8sConfig
	// ReportResult is called with the final TaskResult for each completed step.
	ReportResult func(proto.TaskResult) error
	LogClient    logsink.PushClient
}

// Runtime manages K8s pipeline workloads dispatched directly in-process.
// It uses K8sDriver to satisfy the pdriver.Driver interface, making
// K8s execution share the same lifecycle contract as baremetal/docker.
type Runtime struct {
	cfg        Config
	driver     pdriver.Driver
	observable pdriver.Observable
	runStopper pdriver.RunStopper
	initErr    error

	mu      sync.Mutex
	handles map[string]*trackedTask // runtimeKey → step, from Dispatch or Resume to its end
	starts  sync.WaitGroup          // Jobs being created
}

type trackedTask struct {
	runID    string
	cancel   context.CancelFunc
	logs     logsink.LogSink
	canceled bool
}

func New(cfg Config) *Runtime {
	driver, err := k8sdriver.New(k8sdriver.Config{
		RuntimeID:            cfg.RuntimeID,
		Namespaces:           cfg.K8s.Namespaces,
		AgentImagePullPolicy: cfg.K8s.AgentImagePullPolicy,
		AgentImage:           cfg.K8s.AgentImage,
		TTLAfterFinished:     cfg.K8s.TTLAfterFinished,
		K8sClient:            cfg.K8s.Client,
	})
	return &Runtime{
		cfg:        cfg,
		driver:     driver,
		observable: driver,
		runStopper: driver,
		initErr:    err,
		handles:    make(map[string]*trackedTask),
	}
}

// InitError reports whether the runtime driver could be constructed.
func (a *Runtime) InitError() error {
	if a == nil {
		return fmt.Errorf("k8s pipeline runtime is nil")
	}
	return a.initErr
}

// Dispatch takes over a step to start; it never refuses one, because the
// cluster schedules the Jobs. The step is registered before Dispatch returns,
// so a cancel finds it, and its Job is created after that.
func (a *Runtime) Dispatch(task *proto.Task) error {
	key := a.runtimeKey(task)
	ctx := a.track(task, key)
	a.starts.Add(1)
	go func() {
		defer a.starts.Done()
		a.start(ctx, task, key)
	}()
	return nil
}

func (a *Runtime) runtimeKey(task *proto.Task) string {
	return pdriver.RuntimeKey(a.cfg.RuntimeID, task.RunID, task.StepName, task.Attempt)
}

func (a *Runtime) start(ctx context.Context, task *proto.Task, key string) {
	handle, namespace, logs, err := a.createJob(task, key)
	a.mu.Lock()
	tracked := a.handles[key]
	tracked.logs = logs
	canceled := tracked.canceled
	a.mu.Unlock()
	if err != nil {
		if !a.untrack(key).canceled {
			a.report(pdriver.TaskHandle(task, key), pdriver.Exit{InfraFailure: err})
		}
		return
	}
	if canceled { // CancelRun may have looked before the Job was there
		a.untrack(key)
		if err := a.driver.Stop(context.Background(), handle, 0); err != nil && !k8serrors.IsNotFound(err) {
			slog.Warn("k8s pipeline: stop canceled step failed", "task_id", handle.TaskID, "err", err)
		}
		return
	}
	go a.observe(ctx, handle)
	if logs != nil {
		go streamJobLogs(ctx, a.cfg.K8s.Client, namespace, handle.RuntimeKey, task, logs)
	}
}

// createJob prepares the step and creates its Job. A cancel or a server stop
// does not interrupt it: a request cut off halfway could leave a Job behind.
// The returned sink must be stopped, also after an error.
func (a *Runtime) createJob(task *proto.Task, key string) (handle pdriver.Handle, namespace string, logs logsink.LogSink, err error) {
	// Resolve image and namespace here (runtime layer), not inside the driver.
	image, err := pdriver.ResolveImage(task, pdriver.K8sImage)
	if err != nil {
		return handle, "", nil, err
	}
	namespace, err = pdriver.ResolveNamespace(task)
	if err != nil {
		return handle, "", nil, err
	}
	if len(a.cfg.K8s.Namespaces) > 0 && !slices.Contains(a.cfg.K8s.Namespaces, namespace) {
		return handle, "", nil, fmt.Errorf("k8s pipeline runtime: namespace %q is not in the allowed list", namespace)
	}

	if a.cfg.PlanStep == nil {
		return handle, "", nil, fmt.Errorf("k8s pipeline runtime: PlanStep is required")
	}
	ctx := context.Background()
	plan, err := a.cfg.PlanStep(ctx, task.ProjectID)
	if err != nil {
		return handle, "", nil, fmt.Errorf("plan step access: %w", err)
	}
	task.Access = plan.Access
	if a.cfg.LogClient != nil {
		logs = logsink.NewRedactingSink(logsink.NewBufferedLogSink(task.ProjectID, a.cfg.LogClient), logsink.ValuesFromEnv(task.Env))
	}
	handle, err = a.driver.Start(ctx, task, pdriver.ExecSpec{
		RuntimeKey: key,
		Image:      image,
		Namespace:  namespace,
		InputDir:   plan.InputDir,
		OutputDir:  plan.OutputDir,
		LogSink:    logs,
	})
	return handle, namespace, logs, err
}

// Close waits, bounded by ctx, for the Jobs being created, so that a restart
// finds each step's Job or its recorded failure. Created Jobs run on.
func (a *Runtime) Close(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		a.starts.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CancelRun stops every Kubernetes Job for runID in the configured namespaces.
// A Job that is still being created is deleted by start.
func (a *Runtime) CancelRun(ctx context.Context, runID string) error {
	if runID == "" {
		return nil
	}
	if a.initErr != nil {
		return a.initErr
	}
	if len(a.cfg.K8s.Namespaces) == 0 {
		return fmt.Errorf("k8s pipeline runtime: at least one namespace is required for run cancellation")
	}
	a.mu.Lock()
	for _, tracked := range a.handles {
		if tracked.runID == runID {
			tracked.canceled = true
			tracked.cancel()
		}
	}
	a.mu.Unlock()
	for _, namespace := range a.cfg.K8s.Namespaces {
		if err := a.runStopper.StopRun(ctx, runID, namespace); err != nil {
			return err
		}
	}
	return nil
}

// Resume takes over the Job an earlier server process created for the task's
// attempt. Its result is reported like a dispatched one's.
func (a *Runtime) Resume(task *proto.Task) {
	key := a.runtimeKey(task)
	ctx := a.track(task, key)
	handle, err := a.driver.Recover(context.Background(), task, key)
	if err != nil {
		a.untrack(key)
		go a.report(pdriver.TaskHandle(task, key), pdriver.Exit{InfraFailure: err}) // the caller holds the queue's lock
		return
	}
	go a.observe(ctx, handle)
}

// track registers the step for cancellation. The returned context ends when
// the step is over or canceled.
func (a *Runtime) track(task *proto.Task, key string) context.Context {
	parentCtx := a.cfg.Context
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	waitCtx, cancel := context.WithCancel(parentCtx)
	a.mu.Lock()
	a.handles[key] = &trackedTask{runID: task.RunID, cancel: cancel}
	a.mu.Unlock()
	return waitCtx
}

// untrack undoes track and stops the step's log sink.
func (a *Runtime) untrack(key string) *trackedTask {
	a.mu.Lock()
	tracked := a.handles[key]
	delete(a.handles, key)
	a.mu.Unlock()
	tracked.cancel()
	if tracked.logs != nil {
		tracked.logs.Stop()
	}
	return tracked
}

func (a *Runtime) observe(ctx context.Context, handle pdriver.Handle) {
	defer a.untrack(handle.RuntimeKey)

	exit, err := a.driver.Wait(ctx, handle)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("k8s pipeline: wait failed", "task_id", handle.TaskID, "err", err)
		}
		return
	}

	a.report(handle, exit)
}

func (a *Runtime) report(handle pdriver.Handle, exit pdriver.Exit) {
	if a.cfg.ReportResult == nil {
		return
	}
	if err := a.cfg.ReportResult(buildResult(handle, exit)); err != nil {
		slog.Warn("k8s pipeline: report result failed", "task_id", handle.TaskID, "err", err)
	}
}

// logRetryWarnEvery bounds how often streamJobLogs logs a retrying failure —
// often enough that a persistent problem (missing pods/log RBAC, a
// NetworkPolicy blocking the kubelet log fetch, the pod evicted before the
// stream opens) is visible in server logs within a few seconds, rare enough
// that the expected handful of retries during normal pod/container startup
// doesn't spam them.
const logRetryWarnEvery = 10

func streamJobLogs(ctx context.Context, client kubernetes.Interface, namespace, jobName string, task *proto.Task, sink logsink.LogSink) {
	if client == nil || sink == nil {
		return
	}
	var podName string
	for attempt := 0; podName == ""; attempt++ {
		pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + jobName})
		// Wait for a started container: a follow stream opened on a pod that
		// was just created (not yet scheduled) can succeed with an empty body
		// and end at once, which lost every line of a short Job.
		if err == nil && len(pods.Items) > 0 && containerStarted(&pods.Items[0]) {
			podName = pods.Items[0].Name
			break
		}
		if err != nil && attempt%logRetryWarnEvery == 0 {
			slog.Warn("k8s pipeline: list job pod failed, retrying", "run_id", task.RunID, "step", task.StepName, "job", jobName, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
	// Pod discovery can win the race with container startup. Opening logs once
	// in that window returns PodInitializing/ContainerCreating and used to make
	// short Jobs permanently lose all UI logs. Retry until the container is
	// readable or the task observer is canceled — but surface a persistent
	// failure instead of retrying forever in silence (this used to be exactly
	// how a run could complete with zero rows ever written to logs/run_metrics
	// and no trace of why anywhere).
	for attempt := 0; ; attempt++ {
		stream, err := client.CoreV1().Pods(namespace).GetLogs(podName, &corev1.PodLogOptions{Follow: true}).Stream(ctx)
		if err == nil {
			scanner := bufio.NewScanner(stream)
			for scanner.Scan() {
				sink.Append(task.RunID, task.StepName, logsink.StreamCombined, scanner.Text(), time.Now())
			}
			_ = stream.Close()
			return
		}
		if attempt%logRetryWarnEvery == 0 {
			slog.Warn("k8s pipeline: open pod log stream failed, retrying", "run_id", task.RunID, "step", task.StepName, "pod", podName, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// containerStarted reports whether any of the pod's (non-init) containers is
// running or has finished, i.e. has logs to follow.
func containerStarted(pod *corev1.Pod) bool {
	for _, status := range pod.Status.ContainerStatuses {
		if status.State.Running != nil || status.State.Terminated != nil {
			return true
		}
	}
	return false
}

// Observe runs the K8s Job reconcile loop (implements the outer Observe contract).
// The K8s runtime backend calls this in a background goroutine.
func (a *Runtime) Observe(ctx context.Context) {
	if a.initErr != nil {
		slog.Error("k8s pipeline: driver initialization failed", "err", a.initErr)
		return
	}
	// Drive the K8s reconcile loop (signals Wait channels).
	if a.observable != nil {
		a.observable.Observe(ctx)
	}
}

// buildResult constructs a TaskResult from a Driver Exit.
func buildResult(handle pdriver.Handle, exit pdriver.Exit) proto.TaskResult {
	if exit.Result != nil {
		return *exit.Result
	}
	if exit.InfraFailure != nil {
		return proto.TaskResult{
			TaskID:  handle.TaskID,
			Status:  proto.TaskStatusFailed,
			Error:   exit.InfraFailure.Error(),
			EndedAt: time.Now(),
			Attempt: handle.Attempt,
		}
	}
	return proto.TaskResult{
		TaskID:  handle.TaskID,
		Status:  proto.TaskStatusFailed,
		Error:   "k8s job result unavailable",
		EndedAt: time.Now(),
		Attempt: handle.Attempt,
	}
}
