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
	// PrepareStep is access.PrepareStep, called right before an attempt starts.
	PrepareStep func(ctx context.Context, task *proto.Task) (access.StepPlan, error)
	LogStore    logsink.Store
	Complete    func(proto.TaskResult) error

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
		PrepareStep:  cfg.PrepareStep,
		LogStore:     cfg.LogStore,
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
