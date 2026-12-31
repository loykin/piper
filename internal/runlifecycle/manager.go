// Package runlifecycle owns pipeline run creation, cancellation, rerun,
// retry, recovery-after-restart, and the cron-schedule firing path (deleting
// old runs is internal/rundelete's) — the thin layer of DB-row bookkeeping and
// validation that sits above internal/queue.Queue (which owns the actual
// DAG-aware execution engine: retries, cancellation, event emission).
package runlifecycle

import (
	"context"
	"time"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/schedule"
	ischeduler "github.com/loykin/piper/internal/scheduler"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
)

// Deps holds every collaborator the Manager needs, injected by piper.New().
type Deps struct {
	RunRepo      run.Repository
	StepRepo     run.StepRepository
	ScheduleRepo schedule.Repository
	ProjectRepo  project.ExecutionRepository
	ServingRepo  serving.Repository // reads: on_success.deploy
	// TemplateVersions loads a pipeline template version of a project
	// (template.Repository.Get): runs started from a version read its YAML
	// and snapshot through it, and Rerun, Retry and recovery re-derive the
	// snapshot from the run's template_version_id.
	TemplateVersions func(ctx context.Context, projectID, id string) (*template.Template, error)

	Queue       *queue.Queue
	Credentials *credential.Store
	Scheduler   *ischeduler.Scheduler // wired post-construction, see SetScheduler

	// ValidatePipeline is the installation runtime's gate
	// (pipeline.RuntimeValidator, picked at composition): StartRun refuses
	// a pipeline it rejects as invalid run input.
	ValidatePipeline   func(*pipeline.Pipeline) error
	MisfirePolicy      string
	MisfireGracePeriod time.Duration
	StartedAt          time.Time

	// Callback hooks — plain func values so this package never imports piper.
	OnRunStart func(ctx context.Context, runID string, pl *pipeline.Pipeline)
	// DeployService deploys yamlBytes pinned to runID (empty resolves the
	// YAML's run).
	DeployService func(ctx context.Context, projectID string, yamlBytes []byte, runID string) (*serving.Service, error)
	// EnqueuePipelineCreated durably records a pipeline_run.created MLflow
	// export event (docs/design/mlflow-tracking-adapter.md section 7.1) for a
	// newly created run, if the project has an MLflow integration
	// configured to export pipelines. A plain func value so this package
	// doesn't import internal/integration/mlflow — piper.go wires the real
	// implementation (mlflow.EnqueuePipelineRunCreated closed over the
	// mlflow/outbox repositories). nil is a valid no-op (e.g. embedders that
	// never call piper.New's MLflow wiring path). Must be fast (a local DB
	// read + durable write only, never an outbound MLflow call — see design
	// doc section 4.3) and must never fail run creation: runs.go's call
	// sites only log a returned error.
	EnqueuePipelineCreated func(ctx context.Context, r *run.Run) error
}

// Manager owns run creation, mutation, recovery, retention, and scheduled
// firing. It has no state beyond Deps.
type Manager struct {
	deps Deps
}

// New creates a Manager. Deps.Scheduler may be left zero and wired later via
// SetScheduler, since ischeduler.New(fireFunc) needs Manager.ScheduleFired
// as its fireFunc, creating a construction-order cycle with the Scheduler
// itself.
func New(deps Deps) *Manager {
	return &Manager{deps: deps}
}

// SetScheduler wires the *ischeduler.Scheduler into the Manager after
// construction. Mirrors *queue.Queue's own post-New() setter idiom
// (SetEventPublisher/SetBackend/SetRetryPolicy/...).
func (m *Manager) SetScheduler(s *ischeduler.Scheduler) { m.deps.Scheduler = s }
