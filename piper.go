// Package piper is the public embedding API of Piper: the configuration
// types, New, and the Piper methods below. It is the only public API of this
// module: every other package lives under internal/ and cannot be imported
// from outside it. The type names below and in config.go are the public names
// of the internal types this API's signatures use.
//
//	cfg := piper.DefaultConfig()
//	cfg.Server.SecretEncryptionKey = "pbkdf2:replace-with-a-strong-passphrase"
//	p, err := piper.New(cfg)
//	result, err := p.RunFile(ctx, "train.yaml")
//
// Composition lives in internal/app (the bundling root), which builds the
// control plane (internal/controlplane) and the execution plane
// (internal/execplane); this package only delegates to them.
package piper

import (
	"context"
	"net/http"
	"time"

	"github.com/loykin/piper/internal/app"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
)

// Public names of the domain types in the Piper method signatures. They are
// defined by their owning internal package; field documentation is there.
type (
	// Pipeline is a parsed pipeline definition (Parse, RunPipeline).
	Pipeline = pipeline.Pipeline
	// RunResult is the outcome of a run that was waited for (Run, RunFile).
	RunResult = pipeline.RunResult
	// Service is a deployed model service (DeployService, ListServices).
	Service = serving.Service
	// OwnerResolver picks the Owner Member of a new project
	// (DefaultProjectOwner, ServeOption.ProjectOwner).
	OwnerResolver = project.OwnerResolver
)

// Piper is the library entry point.
type Piper struct {
	app *app.App
}

// ErrNoExecutionPlane answers an execution-plane call on a Piper built
// without runtime.type (a control-plane-only Home).
var ErrNoExecutionPlane = app.ErrNoExecutionPlane

// New builds a Home from cfg and starts its background work: the control
// plane and, when cfg.Runtime.Type is set, the Local Member's execution
// plane. Call Close when done.
func New(cfg Config) (*Piper, error) {
	a, err := app.New(cfg)
	if err != nil {
		return nil, err
	}
	return &Piper{app: a}, nil
}

// NewMember builds a federation Member from cfg: the execution plane only.
// Run it with RunMemberTunnel and ServeWorkload. Call Close when done.
func NewMember(cfg Config) (*Piper, error) {
	a, err := app.NewMember(cfg)
	if err != nil {
		return nil, err
	}
	return &Piper{app: a}, nil
}

// Close stops background goroutines and closes the databases.
func (p *Piper) Close() error { return p.app.Close() }

// Config returns the configuration p was built from.
func (p *Piper) Config() Config { return p.app.Config() }

func (p *Piper) exec() (*execplane.App, error) { return p.app.Execution() }

// Settings returns this process's execution plane's capability state (zero
// without one).
func (p *Piper) Settings() SystemSettings {
	e, err := p.exec()
	if err != nil {
		return SystemSettings{}
	}
	return e.Settings()
}

// Serve runs the control listener (UI and /api on Config.Server.Addr or
// opt.Addr) and, with a Local Member, the workload listener (/store,
// /metrics, /health on Config.Runtime.WorkloadAddr), with Config.Server.TLS.
func (p *Piper) Serve(ctx context.Context, opt ServeOption) error { return p.app.Serve(ctx, opt) }

// ServeWorkload serves only the workload listener (/store, /metrics,
// /health) on Config.Runtime.WorkloadAddr, with Config.Server.TLS. A
// federation Member runs it so its own workloads reach its own store.
func (p *Piper) ServeWorkload(ctx context.Context) error { return p.app.ServeWorkload(ctx) }

// Handler returns the control-plane HTTP handler for mounting on a
// caller-owned server. extra, when non-nil, runs before the piper API. It
// serves no workload route; see WorkloadHandler.
func (p *Piper) Handler(extra http.Handler) http.Handler { return p.app.Handler(extra) }

// WorkloadHandler returns the workload router (/store for docker and k8s,
// /metrics, /health) for embedders that run their own http.Server. Serve it
// at the address Config.Runtime.WorkloadURL points at.
func (p *Piper) WorkloadHandler() http.Handler { return p.app.WorkloadHandler() }

// Parse parses pipeline YAML without running it.
func (p *Piper) Parse(yamlBytes []byte) (*Pipeline, error) { return pipeline.Parse(yamlBytes) }

// ParseFile parses a pipeline YAML file without running it.
func (p *Piper) ParseFile(path string) (*Pipeline, error) { return pipeline.ParseFile(path) }

// The methods below are the execution plane's library API. They act on this
// process's own execution plane directly and write no directory entry; on a
// control-plane-only Home they return ErrNoExecutionPlane.

// Run runs pipeline YAML through the configured runtime and waits for it.
func (p *Piper) Run(ctx context.Context, yamlBytes []byte) (*RunResult, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.Run(ctx, yamlBytes)
}

// RunFile runs a pipeline YAML file through the configured runtime and waits for it.
func (p *Piper) RunFile(ctx context.Context, path string) (*RunResult, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.RunFile(ctx, path)
}

// RunPipeline runs a parsed pipeline through the configured runtime and waits for it.
func (p *Piper) RunPipeline(ctx context.Context, pl *Pipeline) (*RunResult, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.RunPipeline(ctx, pl)
}

// RunPipelineOpts is RunPipeline with project, builtin vars and params.
func (p *Piper) RunPipelineOpts(ctx context.Context, pl *Pipeline, opts RunOptions) (*RunResult, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.RunPipelineOpts(ctx, pl, opts)
}

// StartRun queues a run without waiting for it and returns its ID.
func (p *Piper) StartRun(ctx context.Context, yaml string, params map[string]any, vars BuiltinVars) (string, error) {
	e, err := p.exec()
	if err != nil {
		return "", err
	}
	return e.StartRun(ctx, yaml, params, vars)
}

// CancelRun cancels a queued or running run of projectID.
func (p *Piper) CancelRun(ctx context.Context, projectID, runID string) error {
	e, err := p.exec()
	if err != nil {
		return err
	}
	return e.CancelRun(ctx, projectID, runID)
}

// RerunRun re-executes a run of projectID, optionally limited to its failed steps.
func (p *Piper) RerunRun(ctx context.Context, projectID, runID string, failedOnly bool) (string, error) {
	e, err := p.exec()
	if err != nil {
		return "", err
	}
	return e.RerunRun(ctx, projectID, runID, failedOnly)
}

// RetryStep retries a single failed step within a run of projectID.
func (p *Piper) RetryStep(ctx context.Context, projectID, runID, stepName string) (string, error) {
	e, err := p.exec()
	if err != nil {
		return "", err
	}
	return e.RetryStep(ctx, projectID, runID, stepName)
}

// BackfillSchedule creates runs for every cron tick of a schedule of
// projectID in [from, to].
func (p *Piper) BackfillSchedule(ctx context.Context, projectID, id string, from, to time.Time) ([]string, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.BackfillSchedule(ctx, projectID, id, from, to)
}

// DeployService parses a ModelService YAML and deploys it in projectID.
func (p *Piper) DeployService(ctx context.Context, projectID string, yamlBytes []byte) (*Service, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.DeployService(ctx, projectID, yamlBytes)
}

// StopService stops a deployed service.
func (p *Piper) StopService(ctx context.Context, projectID, name string) error {
	e, err := p.exec()
	if err != nil {
		return err
	}
	return e.StopService(ctx, projectID, name)
}

// DeleteService stops a service and deletes its record.
func (p *Piper) DeleteService(ctx context.Context, projectID, name string) error {
	e, err := p.exec()
	if err != nil {
		return err
	}
	return e.DeleteService(ctx, projectID, name)
}

// RestartService redeploys a service from its stored spec.
func (p *Piper) RestartService(ctx context.Context, projectID, name string) error {
	e, err := p.exec()
	if err != nil {
		return err
	}
	return e.RestartService(ctx, projectID, name)
}

// ListServices lists every service of the project in ctx.
func (p *Piper) ListServices(ctx context.Context) ([]*Service, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.ListServices(ctx)
}

// GetService returns a service of the project in ctx by name.
func (p *Piper) GetService(ctx context.Context, name string) (*Service, error) {
	e, err := p.exec()
	if err != nil {
		return nil, err
	}
	return e.GetService(ctx, name)
}

// CleanupProjectLiveResources stops and deletes every live run, notebook and
// service of a project.
func (p *Piper) CleanupProjectLiveResources(ctx context.Context, projectID string) error {
	e, err := p.exec()
	if err != nil {
		return err
	}
	return e.CleanupProjectLiveResources(ctx, projectID)
}

// StorageSettings returns the read-only artifact storage diagnostic.
func (p *Piper) StorageSettings() (StorageSettingsView, error) {
	e, err := p.exec()
	if err != nil {
		return StorageSettingsView{}, err
	}
	return e.StorageSettings()
}

// TestStorageSettings opens a candidate storage configuration without
// applying it and reports whether it works.
func (p *Piper) TestStorageSettings(ctx context.Context, cfg StorageTestRequest) (StorageTestResult, error) {
	e, err := p.exec()
	if err != nil {
		return StorageTestResult{}, err
	}
	return e.TestStorageSettings(ctx, cfg), nil
}

// SyncFederationMembers reconciles a Home's Member directory with memberIDs.
func (p *Piper) SyncFederationMembers(ctx context.Context, homeID string, memberIDs []string) error {
	return p.app.SyncFederationMembers(ctx, homeID, memberIDs)
}

// RecordFederationMemberConnection appends a Member's connection audit event
// (the tunnel server's ServerConfig.OnConnectionChanged).
func (p *Piper) RecordFederationMemberConnection(ctx context.Context, homeID, memberID string, connected bool) error {
	return p.app.RecordFederationMemberConnection(ctx, homeID, memberID, connected)
}

// RunMemberTunnel serves p's execution plane as a federation Member over
// the outbound tunnel to its Home (cfg) until ctx ends, reconnecting on
// disconnect. Every call from the Home is verified against cfg.Token before
// it reaches the Member.
func (p *Piper) RunMemberTunnel(ctx context.Context, cfg MemberTunnelConfig) error {
	return p.app.RunMemberTunnel(ctx, cfg)
}

// DefaultProjectOwner is the owner resolver of a Home whose possible owners
// are its Local Member (hasLocal) and the configured remote Members: an
// empty owner_member_id means member-local with a Local Member and answers
// 400 without one ("owner_member_id is required: this Home has no Local
// Member").
func DefaultProjectOwner(hasLocal bool, remote map[string]bool) OwnerResolver {
	return controlplane.DefaultOwner(hasLocal, remote)
}
