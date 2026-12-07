package pipelinedispatch

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/loykin/piper/internal/access"
	iagent "github.com/loykin/piper/internal/agent"
	"github.com/loykin/piper/internal/directruntime"
	"github.com/loykin/piper/internal/logsink"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	dockerdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver/docker"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
)

const localDockerRuntimeID = "piper-docker-runtime"

// DockerBackendConfig configures direct, in-process Docker pipeline
// execution. No worker tunnel is involved.
type DockerBackendConfig struct {
	Network     string
	Concurrency int
	// PlanStep is access.Planner.Step (store access and step roots).
	PlanStep    func(ctx context.Context, projectID string) (access.StepPlan, error)
	LogClient   logsink.PushClient
	Complete    func(proto.TaskResult) error
	RenewLeases func(runtimeID string, taskIDs []string)

	// Driver overrides the constructed dockerdriver.Driver. Test-only; nil
	// in production builds the real driver via dockerdriver.New.
	Driver pdriver.Driver
}

// DockerBackend adapts the existing Docker Start/Wait/Stop/Recover lifecycle
// to Queue's in-process ExecutionBackend contract, mirroring K8sBackend.
type DockerBackend struct {
	runtime *directruntime.Runtime
	driver  pdriver.Driver

	// Serialize dispatch with cancellation so a successful cancellation cannot
	// be followed by a late container creation from an already-scheduled call.
	mu       sync.Mutex
	canceled map[string]*time.Timer
}

func NewDockerBackend(cfg DockerBackendConfig) (*DockerBackend, error) {
	driver := cfg.Driver
	if driver == nil {
		d, err := dockerdriver.New(dockerdriver.Config{
			RuntimeID: localDockerRuntimeID,
			Network:   cfg.Network,
		})
		if err != nil {
			return nil, fmt.Errorf("docker runtime backend: %w", err)
		}
		driver = d
	}

	w, err := directruntime.New(directruntime.Config{
		RuntimeID:   localDockerRuntimeID,
		Driver:      driver,
		Concurrency: cfg.Concurrency,
		ResolveImage: func(task *proto.Task) (string, error) {
			return pdriver.ResolveImage(task, "docker")
		},
		PlanStep:     cfg.PlanStep,
		LogClient:    cfg.LogClient,
		ReportResult: cfg.Complete,
		RenewLeases: func(taskIDs []string) error {
			if cfg.RenewLeases != nil {
				cfg.RenewLeases(localDockerRuntimeID, taskIDs)
			}
			return nil
		},
	})
	if err != nil {
		if closer, ok := driver.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
		return nil, err
	}
	return &DockerBackend{runtime: w, driver: driver, canceled: make(map[string]*time.Timer)}, nil
}

func (b *DockerBackend) Dispatch(ctx context.Context, task *proto.Task) error {
	if b == nil || b.runtime == nil {
		return fmt.Errorf("docker runtime backend is not configured")
	}
	if err := validateDirectPlacement(task, "docker runtime", "docker"); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, canceled := b.canceled[task.RunID]; canceled {
		return fmt.Errorf("docker runtime dispatch: run %s was canceled before dispatch", task.RunID)
	}
	err := b.runtime.Dispatch(ctx, task)
	var busy *iagent.BusyError
	if errors.As(err, &busy) {
		return &queue.DispatchError{Retryable: true, Err: err}
	}
	return err
}

func (b *DockerBackend) CancelRun(ctx context.Context, runID string) error {
	if b == nil || b.runtime == nil || runID == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.markCanceledLocked(runID)
	return b.runtime.CancelRun(ctx, runID)
}

func (b *DockerBackend) ReleaseRun(runID string) {
	b.mu.Lock()
	if timer := b.canceled[runID]; timer != nil {
		timer.Stop()
		delete(b.canceled, runID)
	}
	b.mu.Unlock()
}

// Observe recovers containers from a previous Piper process and renews leases
// until ctx is canceled.
func (b *DockerBackend) Observe(ctx context.Context) {
	if b != nil && b.runtime != nil {
		b.runtime.Observe(ctx)
	}
}

// Close releases the underlying Docker daemon client connection. Unlike
// kubernetes.Interface, a real dockerclient.APIClient holds an open
// connection that must be closed on shutdown.
func (b *DockerBackend) Close() error {
	if b == nil || b.driver == nil {
		return nil
	}
	if closer, ok := b.driver.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

func (b *DockerBackend) markCanceledLocked(runID string) {
	if old := b.canceled[runID]; old != nil {
		old.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Minute, func() {
		b.mu.Lock()
		if b.canceled[runID] == timer {
			delete(b.canceled, runID)
		}
		b.mu.Unlock()
	})
	b.canceled[runID] = timer
}

var (
	_ queue.ExecutionBackend  = (*DockerBackend)(nil)
	_ queue.CancelableBackend = (*DockerBackend)(nil)
	_ queue.RunOwner          = (*DockerBackend)(nil)
)
