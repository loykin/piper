// Package piper is the public embedding API of Piper: the configuration
// types, New, and the Piper methods below. It is the only stable API in this
// module; pkg/* and internal/* may change between releases.
//
//	cfg := piper.DefaultConfig()
//	cfg.Server.SecretEncryptionKey = "pbkdf2:replace-with-a-strong-passphrase"
//	p, err := piper.New(cfg)
//	result, err := p.RunFile(ctx, "train.yaml")
//
// Server composition (runtimes, routes, background work) lives in
// internal/app; this package only delegates to it.
package piper

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/loykin/piper/internal/app"
	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/serving"
)

// Piper is the library entry point.
type Piper struct {
	app *app.App
}

// New builds a Piper from cfg and starts its background work. Call Close
// when done.
func New(cfg Config) (*Piper, error) {
	a, err := app.New(cfg)
	if err != nil {
		return nil, err
	}
	return &Piper{app: a}, nil
}

// Close stops background goroutines and closes the store.
func (p *Piper) Close() error { return p.app.Close() }

// Config returns the effective configuration.
func (p *Piper) Config() Config { return p.app.Config() }

// Settings returns the current server capability state.
func (p *Piper) Settings() SystemSettings { return p.app.Settings() }

// Serve runs the piper HTTP server (HTTP or HTTPS per Config.Server.TLS).
func (p *Piper) Serve(ctx context.Context, opt ServeOption) error { return p.app.Serve(ctx, opt) }

// Handler returns the Piper HTTP handler for mounting on a caller-owned
// server. extra, when non-nil, runs before the piper API.
func (p *Piper) Handler(extra http.Handler) http.Handler { return p.app.Handler(extra) }

// HandlerContext is Handler with a context argument for symmetry with Serve.
func (p *Piper) HandlerContext(ctx context.Context, extra http.Handler) http.Handler {
	return p.app.HandlerContext(ctx, extra)
}

// Parse parses pipeline YAML without running it.
func (p *Piper) Parse(yamlBytes []byte) (*pipeline.Pipeline, error) { return p.app.Parse(yamlBytes) }

// ParseFile parses a pipeline YAML file without running it.
func (p *Piper) ParseFile(path string) (*pipeline.Pipeline, error) { return p.app.ParseFile(path) }

// Run runs pipeline YAML through the configured runtime and waits for it.
func (p *Piper) Run(ctx context.Context, yamlBytes []byte) (*pipeline.RunResult, error) {
	return p.app.Run(ctx, yamlBytes)
}

// RunFile runs a pipeline YAML file through the configured runtime and waits for it.
func (p *Piper) RunFile(ctx context.Context, path string) (*pipeline.RunResult, error) {
	return p.app.RunFile(ctx, path)
}

// RunPipeline runs a parsed pipeline through the configured runtime and waits for it.
func (p *Piper) RunPipeline(ctx context.Context, pl *pipeline.Pipeline) (*pipeline.RunResult, error) {
	return p.app.RunPipeline(ctx, pl)
}

// RunPipelineOpts is RunPipeline with project, builtin vars and params.
func (p *Piper) RunPipelineOpts(ctx context.Context, pl *pipeline.Pipeline, opts RunOptions) (*pipeline.RunResult, error) {
	return p.app.RunPipelineOpts(ctx, pl, opts)
}

// StartRun queues a run without waiting for it and returns its ID.
func (p *Piper) StartRun(ctx context.Context, yaml string, params map[string]any, vars BuiltinVars) (string, error) {
	return p.app.StartRun(ctx, yaml, params, vars)
}

// CancelRun cancels a queued or running run.
func (p *Piper) CancelRun(ctx context.Context, runID string) error {
	return p.app.CancelRun(ctx, runID)
}

// RerunRun re-executes a run, optionally limited to its failed steps.
func (p *Piper) RerunRun(ctx context.Context, runID string, failedOnly bool) (string, error) {
	return p.app.RerunRun(ctx, runID, failedOnly)
}

// RetryStep retries a single failed step within a run.
func (p *Piper) RetryStep(ctx context.Context, runID, stepName string) (string, error) {
	return p.app.RetryStep(ctx, runID, stepName)
}

// BackfillSchedule creates runs for every cron tick of a schedule in [from, to].
func (p *Piper) BackfillSchedule(ctx context.Context, id string, from, to time.Time) ([]string, error) {
	return p.app.BackfillSchedule(ctx, id, from, to)
}

// DeployService parses a ModelService YAML and deploys it in projectID.
func (p *Piper) DeployService(ctx context.Context, projectID string, yamlBytes []byte) (*serving.Service, error) {
	return p.app.DeployService(ctx, projectID, yamlBytes)
}

// StopService stops a deployed service.
func (p *Piper) StopService(ctx context.Context, projectID, name string) error {
	return p.app.StopService(ctx, projectID, name)
}

// DeleteService stops a service and deletes its record.
func (p *Piper) DeleteService(ctx context.Context, projectID, name string) error {
	return p.app.DeleteService(ctx, projectID, name)
}

// RestartService redeploys a service from its stored spec.
func (p *Piper) RestartService(ctx context.Context, projectID, name string) error {
	return p.app.RestartService(ctx, projectID, name)
}

// ListServices lists every service.
func (p *Piper) ListServices(ctx context.Context) ([]*serving.Service, error) {
	return p.app.ListServices(ctx)
}

// GetService returns a service by name.
func (p *Piper) GetService(ctx context.Context, name string) (*serving.Service, error) {
	return p.app.GetService(ctx, name)
}

// CleanupProjectLiveResources stops and deletes every live run, notebook and
// service of a project.
func (p *Piper) CleanupProjectLiveResources(ctx context.Context, projectID string) error {
	return p.app.CleanupProjectLiveResources(ctx, projectID)
}

// StorageSettings returns the read-only artifact storage diagnostic.
func (p *Piper) StorageSettings() (StorageSettingsView, error) { return p.app.StorageSettings() }

// TestStorageSettings opens a candidate storage configuration without
// applying it and reports whether it works.
func (p *Piper) TestStorageSettings(ctx context.Context, cfg StorageConfig) StorageTestResult {
	return p.app.TestStorageSettings(ctx, cfg)
}

// ListStorageObjects lists one level of the artifact store under prefix.
func (p *Piper) ListStorageObjects(ctx context.Context, prefix string, limit, offset int) ([]StorageObjectInfo, int, error) {
	return p.app.ListStorageObjects(ctx, prefix, limit, offset)
}

// OpenStorageObject opens an object for download and returns its content type.
func (p *Piper) OpenStorageObject(ctx context.Context, key string) (io.ReadCloser, string, error) {
	return p.app.OpenStorageObject(ctx, key)
}

// DeleteStorageObject removes objects from the artifact store.
func (p *Piper) DeleteStorageObject(ctx context.Context, keys ...string) error {
	return p.app.DeleteStorageObject(ctx, keys...)
}

// UploadStorageObject stores one file under key.
func (p *Piper) UploadStorageObject(ctx context.Context, key string, r io.Reader, size int64) error {
	return p.app.UploadStorageObject(ctx, key, r, size)
}

// SetProjectOwner updates a Home's project directory entry to memberID.
func (p *Piper) SetProjectOwner(ctx context.Context, homeID, projectID, memberID, actorID string) (bool, error) {
	return p.app.SetProjectOwner(ctx, homeID, projectID, memberID, actorID)
}

// SyncFederationMembers reconciles a Home's Member directory with memberIDs.
func (p *Piper) SyncFederationMembers(ctx context.Context, homeID string, memberIDs []string) error {
	return p.app.SyncFederationMembers(ctx, homeID, memberIDs)
}

// SetFederationMemberConnected records a Member's tunnel connection state.
func (p *Piper) SetFederationMemberConnected(ctx context.Context, homeID, memberID string, connected bool) error {
	return p.app.SetFederationMemberConnected(ctx, homeID, memberID, connected)
}

// LocalMemberClient serves Member-owned run and project requests in-process.
type LocalMemberClient = app.LocalMemberClient

// NewLocalMemberClient wraps p as an in-process Member client.
func NewLocalMemberClient(p *Piper) LocalMemberClient { return app.NewLocalMemberClient(p.app) }
