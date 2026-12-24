package pipelinedispatch

import (
	"context"
	"fmt"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/directruntime"
	"github.com/loykin/piper/internal/logsink"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	baremetaldriver "github.com/loykin/piper/internal/pipeline/pipelinedriver/baremetal"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
)

const localBaremetalRuntimeID = "piper-baremetal-runtime"

// BaremetalBackendConfig configures direct, in-process baremetal (subprocess)
// pipeline execution.
type BaremetalBackendConfig struct {
	MetaDir     string // directory for metadata + PID sidecar files; required
	Concurrency int
	// PlanStep is the composed access step planner (store access and step roots).
	PlanStep func(ctx context.Context, projectID string) (access.StepPlan, error)
	// RemoteStore is true when using S3 or other remote artifact store, for
	// best-effort crash-residue cleanup logging in the baremetal driver.
	RemoteStore bool
	LogClient   logsink.PushClient
	Complete    func(proto.TaskResult) error

	// Driver overrides the constructed baremetaldriver.Driver. Test-only; nil
	// in production builds the real driver via baremetaldriver.New.
	Driver pdriver.Driver
}

// BaremetalBackend is directruntime.Runtime on the baremetal driver.
type BaremetalBackend struct {
	*directruntime.Runtime
}

func NewBaremetalBackend(cfg BaremetalBackendConfig) (*BaremetalBackend, error) {
	driver := cfg.Driver
	if driver == nil {
		d, err := baremetaldriver.New(baremetaldriver.Config{
			MetaDir:     cfg.MetaDir,
			RemoteStore: cfg.RemoteStore,
		})
		if err != nil {
			return nil, fmt.Errorf("baremetal runtime backend: %w", err)
		}
		driver = d
	}

	w, err := directruntime.New(directruntime.Config{
		RuntimeID:   localBaremetalRuntimeID,
		Driver:      driver,
		Concurrency: cfg.Concurrency,
		// No ResolveImage: baremetal subprocesses have no image concept.
		PlanStep:     cfg.PlanStep,
		LogClient:    cfg.LogClient,
		ReportResult: cfg.Complete,
	})
	if err != nil {
		return nil, err
	}
	return &BaremetalBackend{Runtime: w}, nil
}

var _ queue.ExecutionBackend = (*BaremetalBackend)(nil)
