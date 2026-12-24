package pipelinedispatch

import (
	"context"
	"errors"
	"fmt"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/directruntime"
	"github.com/loykin/piper/internal/logsink"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	dockerdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver/docker"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
)

const localDockerRuntimeID = "piper-docker-runtime"

// DockerBackendConfig configures direct, in-process Docker pipeline
// execution.
type DockerBackendConfig struct {
	Network     string
	Concurrency int
	// PlanStep is the composed access step planner (store access and step roots).
	PlanStep  func(ctx context.Context, projectID string) (access.StepPlan, error)
	LogClient logsink.PushClient
	Complete  func(proto.TaskResult) error

	// Driver overrides the constructed dockerdriver.Driver. Test-only; nil
	// in production builds the real driver via dockerdriver.New.
	Driver pdriver.Driver
}

// DockerBackend is directruntime.Runtime on the docker driver.
type DockerBackend struct {
	*directruntime.Runtime
	driver pdriver.Driver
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
			return pdriver.ResolveImage(task, pdriver.DockerImage)
		},
		PlanStep:     cfg.PlanStep,
		LogClient:    cfg.LogClient,
		ReportResult: cfg.Complete,
	})
	if err != nil {
		if closer, ok := driver.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
		return nil, err
	}
	return &DockerBackend{Runtime: w, driver: driver}, nil
}

// Close waits for the steps being started, then releases the Docker client,
// which, unlike kubernetes.Interface, holds an open connection.
func (b *DockerBackend) Close(ctx context.Context) error {
	err := b.Runtime.Close(ctx)
	if closer, ok := b.driver.(interface{ Close() error }); ok {
		err = errors.Join(err, closer.Close())
	}
	return err
}

var _ queue.ExecutionBackend = (*DockerBackend)(nil)
