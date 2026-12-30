package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/loykin/piper/internal/access"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	k8slauncher "github.com/loykin/piper/internal/pipeline/pipelinedriver/k8slauncher"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/workloadlog"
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
	PodTemplate          corev1.PodTemplateSpec // the server's default
}

// Config holds K8s pipeline runtime configuration grouped by layer.
type Config struct {
	RuntimeID string
	// PrepareStep is access.PrepareStep, called right before an attempt starts
	// and never for one that is resumed. It clears what an earlier attempt
	// stored and answers the step's store access (written into task.Access,
	// delivered in the per-task Secret) and its roots. Required.
	PrepareStep func(ctx context.Context, task *proto.Task) (access.StepPlan, error)
	K8s         K8sConfig
	// ReportResult is called with the final TaskResult for each completed step.
	ReportResult func(proto.TaskResult) error
}

// Runtime runs pipeline steps as Kubernetes Jobs. handles is the only record
// of them: k8slauncher makes the API calls and Observe follows the Jobs.
type Runtime struct {
	cfg      Config
	launcher *k8slauncher.Launcher

	mu      sync.Mutex
	handles map[string]*trackedTask // runtimeKey → step, from Dispatch or Resume to its end
	starts  sync.WaitGroup          // Jobs being created
}

type trackedTask struct {
	key       string // runtime key and Job name
	task      *proto.Task
	namespace string
	startedAt time.Time // when its Job was there to follow; zero before
	canceled  bool      // canceled while its Job was being created
}

func New(cfg Config) (*Runtime, error) {
	if cfg.K8s.Client == nil {
		return nil, fmt.Errorf("k8s pipeline runtime: client is required")
	}
	if ttl := cfg.K8s.TTLAfterFinished; ttl != nil && *ttl > 0 && *ttl < 30 {
		return nil, fmt.Errorf("k8s pipeline runtime: TTLAfterFinished must be at least 30 seconds")
	}
	return &Runtime{
		cfg: cfg,
		launcher: k8slauncher.NewWithClient(k8slauncher.Config{
			AgentImage:           cfg.K8s.AgentImage,
			AgentImagePullPolicy: cfg.K8s.AgentImagePullPolicy,
			TTLAfterFinished:     cfg.K8s.TTLAfterFinished,
			PodTemplate:          cfg.K8s.PodTemplate,
		}, cfg.K8s.Client),
		handles: make(map[string]*trackedTask),
	}, nil
}

// Dispatch takes over a step to start; it never refuses one, because the
// cluster schedules the Jobs. The step is registered before Dispatch returns,
// so a cancel finds it, and its Job is created after that.
func (a *Runtime) Dispatch(task *proto.Task) error {
	step := a.track(task, "", time.Time{})
	a.starts.Add(1)
	go func() {
		defer a.starts.Done()
		a.start(step)
	}()
	return nil
}

func (a *Runtime) start(step *trackedTask) {
	namespace, err := a.createJob(step.task, step.key)
	a.mu.Lock()
	step.namespace = namespace
	canceled := step.canceled
	if err == nil && !canceled {
		step.startedAt = time.Now().UTC()
	}
	a.mu.Unlock()
	if err != nil {
		a.untrack(step)
		if !step.canceled {
			a.report(step.failed(err.Error()))
		}
		return
	}
	if canceled { // CancelRun may have looked before the Job was there
		a.untrack(step)
		if err := a.launcher.DeleteJob(context.Background(), namespace, step.key); err != nil && !k8serrors.IsNotFound(err) {
			slog.Warn("k8s pipeline: stop canceled step failed", "task_id", step.task.ID, "err", err)
		}
	}
}

// createJob prepares the step and creates its Job. A cancel or a server stop
// does not interrupt it: a request cut off halfway could leave a Job behind.
func (a *Runtime) createJob(task *proto.Task, key string) (namespace string, err error) {
	image, err := pdriver.ResolveImage(task, pdriver.K8sImage)
	if err != nil {
		return "", err
	}
	namespace, err = a.resolveNamespace(task)
	if err != nil {
		return "", err
	}
	if a.cfg.PrepareStep == nil {
		return "", fmt.Errorf("k8s pipeline runtime: PrepareStep is required")
	}
	ctx := context.Background()
	plan, err := a.cfg.PrepareStep(ctx, task)
	if err != nil {
		return "", fmt.Errorf("prepare step: %w", err)
	}
	task.Access = plan.Access
	args, err := agent.BuildAgentExec(agent.AgentExecConfig{
		OutputDir:  plan.OutputDir,
		InputDir:   plan.InputDir,
		TaskFile:   "/piper-task/task.json",
		ResultFile: "/dev/termination-log",
	})
	if err != nil {
		return "", fmt.Errorf("build agent args: %w", err)
	}
	if _, err := a.launcher.CreateJob(ctx, namespace, task, key, image, k8slauncher.StepDirs{Input: plan.InputDir, Output: plan.OutputDir}, args, nil); err != nil {
		return namespace, fmt.Errorf("k8s dispatch: %w", err)
	}
	return namespace, nil
}

func (a *Runtime) resolveNamespace(task *proto.Task) (string, error) {
	namespace, err := pdriver.ResolveNamespace(task)
	if err != nil {
		return "", err
	}
	if len(a.cfg.K8s.Namespaces) > 0 && !slices.Contains(a.cfg.K8s.Namespaces, namespace) {
		return "", fmt.Errorf("k8s pipeline runtime: namespace %q is not in the allowed list", namespace)
	}
	return namespace, nil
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
	if len(a.cfg.K8s.Namespaces) == 0 {
		return fmt.Errorf("k8s pipeline runtime: at least one namespace is required for run cancellation")
	}
	var running []*trackedTask
	a.mu.Lock()
	for _, step := range a.handles {
		if step.task.RunID != runID {
			continue
		}
		if step.startedAt.IsZero() {
			step.canceled = true
		} else {
			running = append(running, step)
		}
	}
	a.mu.Unlock()
	for _, step := range running {
		a.untrack(step)
	}
	for _, namespace := range a.cfg.K8s.Namespaces {
		if err := a.launcher.CancelRun(ctx, namespace, runID); err != nil {
			return err
		}
	}
	return nil
}

// Resume takes over the Job an earlier server process created for the task's
// attempt, without looking it up: Observe collects its result or finds it
// missing. It fails only for a namespace this installation may not use.
func (a *Runtime) Resume(task *proto.Task) {
	namespace, err := a.resolveNamespace(task)
	if err != nil {
		step := &trackedTask{task: task}
		go a.report(step.failed(err.Error())) // the caller holds the queue's lock
		return
	}
	a.track(task, namespace, time.Now().UTC())
}

// track records the step.
func (a *Runtime) track(task *proto.Task, namespace string, startedAt time.Time) *trackedTask {
	step := &trackedTask{
		key:       pdriver.RuntimeKey(a.cfg.RuntimeID, task.RunID, task.StepName, task.Attempt),
		task:      task,
		namespace: namespace,
		startedAt: startedAt,
	}
	a.mu.Lock()
	a.handles[step.key] = step
	a.mu.Unlock()
	return step
}

// untrack forgets the step.
func (a *Runtime) untrack(step *trackedTask) {
	a.mu.Lock()
	delete(a.handles, step.key)
	a.mu.Unlock()
}

// Observe follows the recorded steps' Jobs until ctx ends: every 10 seconds it
// reports each step whose Job ended or is gone.
func (a *Runtime) Observe(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		a.collect(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// running returns the recorded steps whose Job was created, by namespace.
func (a *Runtime) running() map[string][]*trackedTask {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string][]*trackedTask)
	for _, step := range a.handles {
		if !step.startedAt.IsZero() {
			out[step.namespace] = append(out[step.namespace], step)
		}
	}
	return out
}

// collect looks once at the Jobs of the running steps. When the API does not
// answer, the step is looked at again the next time.
func (a *Runtime) collect(ctx context.Context) {
	for namespace, steps := range a.running() { // read before the list: every one of these Jobs exists
		jobs, err := a.launcher.Jobs(ctx, namespace)
		if err != nil {
			continue
		}
		for _, step := range steps {
			job, found := jobs[step.key]
			if found && !k8slauncher.JobEnded(job) {
				continue
			}
			result := step.failed("k8s job disappeared before reporting completion")
			if found {
				read, failure, err := a.launcher.JobResult(ctx, job)
				if err != nil {
					continue
				}
				if read != nil {
					result = step.identify(*read)
				} else {
					result = step.failed(failure)
				}
			}
			a.mu.Lock()
			current := a.handles[step.key] == step // else canceled meanwhile
			a.mu.Unlock()
			if current {
				a.report(result)
				a.untrack(step)
			}
		}
	}
}

func (a *Runtime) report(result proto.TaskResult) {
	if a.cfg.ReportResult == nil {
		return
	}
	if err := a.cfg.ReportResult(result); err != nil {
		slog.Warn("k8s pipeline: report result failed", "task_id", result.TaskID, "err", err)
	}
}

// failed is the result of a step that has none of its own.
func (s *trackedTask) failed(reason string) proto.TaskResult {
	return proto.TaskResult{
		ProjectID: s.task.ProjectID,
		TaskID:    s.task.ID,
		Status:    proto.TaskStatusFailed,
		Error:     reason,
		StartedAt: s.startedAt,
		EndedAt:   time.Now().UTC(),
		Attempt:   max(s.task.Attempt, 1),
	}
}

// identify fills in the task a result the agent wrote belongs to, when the
// result does not name it.
func (s *trackedTask) identify(result proto.TaskResult) proto.TaskResult {
	if result.TaskID == "" {
		result.TaskID = s.task.ID
	}
	if result.Attempt == 0 {
		result.Attempt = max(s.task.Attempt, 1)
	}
	return result
}

// Logs reads the log of a step's attempt as workloadlog.Read does, from the
// newest pod of its Job.
func (a *Runtime) Logs(ctx context.Context, step proto.StepAttempt, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	job := &metav1.LabelSelector{MatchLabels: map[string]string{
		"job-name": pdriver.RuntimeKey(a.cfg.RuntimeID, step.RunID, step.StepName, step.Attempt),
	}}
	for _, namespace := range a.cfg.K8s.Namespaces {
		pod, err := k8smanifest.NewestPod(ctx, a.cfg.K8s.Client, namespace, job)
		if err != nil {
			return err
		}
		if pod != nil {
			return k8smanifest.ReadPodLog(ctx, a.cfg.K8s.Client, pod, k8slauncher.StepContainer, cursor, follow, emit)
		}
	}
	return nil
}
