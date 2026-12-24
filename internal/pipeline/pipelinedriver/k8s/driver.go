// Package k8s implements RuntimeDriver for Kubernetes Job execution.
// It wraps k8slauncher.Launcher and exposes the pipelinedriver.Driver interface,
// making K8s participate in the same pipeline worker as baremetal/docker.
package k8sdriver

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/loykin/piper/internal/pipeline/pipelinedriver"
	k8slauncher "github.com/loykin/piper/internal/pipeline/pipelinedriver/k8slauncher"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
	"k8s.io/client-go/kubernetes"
)

// Config configures the K8sDriver.
type Config struct {
	RuntimeID            string
	Namespaces           []string
	AgentImage           string
	AgentImagePullPolicy string
	TTLAfterFinished     *int32
	K8sClient            kubernetes.Interface
}

// Driver wraps k8s.Launcher to implement pipelinedriver.Driver.
// It also implements pipelinedriver.Observable — the Worker must call
// Observe(ctx) in a background goroutine to drive ReconcileJobs polling.
type Driver struct {
	cfg        Config
	launchers  map[string]*k8slauncher.Launcher // namespace → launcher
	launcherMu sync.Mutex

	mu             sync.Mutex
	waiters        map[string]chan pipelinedriver.Exit // runtimeKey → signal channel
	namespaceByKey map[string]string
	// taskToKey maps task.ID → runtimeKey for reconcile callbacks.
	taskToKey map[string]string
}

// New creates a K8sDriver. K8sClient must be non-nil.
func New(cfg Config) (*Driver, error) {
	if cfg.K8sClient == nil {
		return nil, fmt.Errorf("k8s driver: K8sClient is required")
	}
	if cfg.TTLAfterFinished != nil && *cfg.TTLAfterFinished > 0 && *cfg.TTLAfterFinished < 30 {
		return nil, fmt.Errorf("k8s driver: TTLAfterFinished must be at least 30 seconds")
	}
	d := &Driver{
		cfg:            cfg,
		launchers:      make(map[string]*k8slauncher.Launcher),
		waiters:        make(map[string]chan pipelinedriver.Exit),
		namespaceByKey: make(map[string]string),
		taskToKey:      make(map[string]string),
	}
	namespaces := append([]string{}, cfg.Namespaces...)
	if len(namespaces) == 0 {
		namespaces = append(namespaces, "default")
	}
	for _, ns := range namespaces {
		d.launcher(ns)
	}
	return d, nil
}

// Start creates a K8s Job for the given task.
// ExecSpec provides environment-agnostic info; K8sDriver resolves container paths internally.
func (d *Driver) Start(ctx context.Context, task *proto.Task, spec pipelinedriver.ExecSpec) (pipelinedriver.Handle, error) {
	if task == nil {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s driver: task is required")
	}
	if spec.RuntimeKey == "" {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s driver: runtime key is required")
	}
	// Image and namespace are pre-resolved by the K8s worker; drivers must not
	// re-derive them from the task payload.
	image := spec.Image
	if image == "" {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s driver: spec.Image is required (resolve image before calling Start)")
	}
	namespace := spec.Namespace
	if namespace == "" {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s driver: spec.Namespace is required")
	}
	agentArgs, err := agent.BuildAgentExec(agent.AgentExecConfig{
		OutputDir:  spec.OutputDir,
		InputDir:   spec.InputDir,
		TaskFile:   "/piper-task/task.json",
		ResultFile: "/dev/termination-log",
	})
	if err != nil {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s driver: build agent args: %w", err)
	}
	launcher := d.launcher(namespace)
	runtimeKey, err := launcher.CreateJob(ctx, task, spec.RuntimeKey, image, k8slauncher.StepDirs{Input: spec.InputDir, Output: spec.OutputDir}, agentArgs, nil)
	if err != nil {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s dispatch: %w", err)
	}

	return d.track(task, runtimeKey, namespace), nil
}

// Wait blocks until the K8s Job completes or ctx is cancelled.
// Completion is signaled by Observe()'s reconcile loop.
func (d *Driver) Wait(ctx context.Context, handle pipelinedriver.Handle) (pipelinedriver.Exit, error) {
	d.mu.Lock()
	ch := d.waiters[handle.RuntimeKey]
	d.mu.Unlock()

	if ch == nil {
		return pipelinedriver.Exit{InfraFailure: fmt.Errorf("k8s job %q not tracked", handle.RuntimeKey)}, nil
	}

	select {
	case exit := <-ch:
		d.forget(handle)
		return exit, nil
	case <-ctx.Done():
		d.forget(handle)
		return pipelinedriver.Exit{}, ctx.Err()
	}
}

// Stop deletes the K8s Job identified by the handle.
func (d *Driver) Stop(ctx context.Context, handle pipelinedriver.Handle, _ time.Duration) error {
	d.mu.Lock()
	namespace := d.namespaceByKey[handle.RuntimeKey]
	d.mu.Unlock()
	if namespace == "" {
		return fmt.Errorf("k8s driver: namespace is required for stop")
	}
	err := d.launcher(namespace).DeleteJob(ctx, handle.RuntimeKey)
	d.forget(handle)
	return err
}

// StopRun deletes all Jobs for a run, including Jobs not tracked in memory.
func (d *Driver) StopRun(ctx context.Context, runID, namespace string) error {
	if runID == "" {
		return fmt.Errorf("k8s driver: run ID is required")
	}
	if namespace == "" {
		return fmt.Errorf("k8s driver: namespace is required for run cancellation")
	}
	if len(d.cfg.Namespaces) > 0 && !slices.Contains(d.cfg.Namespaces, namespace) {
		return fmt.Errorf("k8s driver: namespace %q is not allowed", namespace)
	}
	return d.launcher(namespace).CancelRun(ctx, runID)
}

// Recover watches the step's Job again without looking it up: the reconcile
// loop (Observe) collects its result, reports it missing, and tries again
// while the API does not answer. It fails only for a namespace this
// installation may not use.
func (d *Driver) Recover(_ context.Context, task *proto.Task, runtimeKey string) (pipelinedriver.Handle, error) {
	namespace, err := pipelinedriver.ResolveNamespace(task)
	if err != nil {
		return pipelinedriver.Handle{}, err
	}
	if len(d.cfg.Namespaces) > 0 && !slices.Contains(d.cfg.Namespaces, namespace) {
		return pipelinedriver.Handle{}, fmt.Errorf("k8s driver: namespace %q is not allowed", namespace)
	}
	handle := d.track(task, runtimeKey, namespace) // before the loop may report the Job
	d.launcher(namespace).WatchJob(runtimeKey, task)
	return handle, nil
}

// track registers the Job as one Wait can wait for.
func (d *Driver) track(task *proto.Task, runtimeKey, namespace string) pipelinedriver.Handle {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.waiters[runtimeKey] = make(chan pipelinedriver.Exit, 1)
	d.taskToKey[task.ID] = runtimeKey
	d.namespaceByKey[runtimeKey] = namespace
	return pipelinedriver.TaskHandle(task, runtimeKey)
}

// Observe implements pipelinedriver.Observable. The Worker calls this in a
// background goroutine. It polls K8s Job status every 10 seconds and signals
// any pending Wait() calls when a job reaches a terminal state.
func (d *Driver) Observe(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		d.reconcileOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *Driver) reconcileOnce(ctx context.Context) {
	for _, launcher := range d.snapshotLaunchers() {
		launcher.ReconcileJobs(ctx, func(_ context.Context, result proto.TaskResult) error {
			d.mu.Lock()
			runtimeKey, ok := d.taskToKey[result.TaskID]
			if !ok {
				runtimeKey = result.TaskID
			}
			ch := d.waiters[runtimeKey]
			d.mu.Unlock()

			if ch != nil {
				exit := pipelinedriver.Exit{Result: &result}
				select {
				case ch <- exit:
				default:
				}
			}
			return nil
		})
	}
}

// ── namespace / launcher helpers ─────────────────────────────────────────────

func (d *Driver) launcher(namespace string) *k8slauncher.Launcher {
	d.launcherMu.Lock()
	defer d.launcherMu.Unlock()
	if l, ok := d.launchers[namespace]; ok {
		return l
	}
	l := k8slauncher.NewWithClient(k8slauncher.Config{
		AgentImage:           d.cfg.AgentImage,
		Namespace:            namespace,
		AgentImagePullPolicy: d.cfg.AgentImagePullPolicy,
		TTLAfterFinished:     d.cfg.TTLAfterFinished,
		RuntimeID:            d.cfg.RuntimeID,
	}, d.cfg.K8sClient)
	d.launchers[namespace] = l
	return l
}

func (d *Driver) snapshotLaunchers() map[string]*k8slauncher.Launcher {
	d.launcherMu.Lock()
	defer d.launcherMu.Unlock()
	out := make(map[string]*k8slauncher.Launcher, len(d.launchers))
	for namespace, launcher := range d.launchers {
		out[namespace] = launcher
	}
	return out
}

func (d *Driver) forget(handle pipelinedriver.Handle) {
	d.mu.Lock()
	delete(d.waiters, handle.RuntimeKey)
	delete(d.taskToKey, handle.TaskID)
	delete(d.namespaceByKey, handle.RuntimeKey)
	d.mu.Unlock()
}

// Verify interface compliance at compile time.
var (
	_ pipelinedriver.Driver     = (*Driver)(nil)
	_ pipelinedriver.Observable = (*Driver)(nil)
	_ pipelinedriver.RunStopper = (*Driver)(nil)
)
