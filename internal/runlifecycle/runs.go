package runlifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/template"
)

// GenScheduleID generates a new schedule ID. Exported for member_project.go's
// schedule.HandlerDeps/template.HandlerDeps wiring.
func GenScheduleID() string { return uuid.NewString() }

func encodeParams(params map[string]any) string {
	if params == nil {
		return "{}"
	}
	b, err := json.Marshal(params)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// StartRunOptions holds parameters for enqueuing a new distributed run.
type StartRunOptions struct {
	RunID      string
	ProjectID  string
	ScheduleID string
	Experiment string
	Params     map[string]any
	Vars       proto.BuiltinVars
	YAML       string // the pipeline text, persisted to DB as the run's pipeline_yaml
	// TemplateVersionID is the template version the run starts from (empty
	// for raw YAML). StartRun reads the version's snapshot key from it.
	TemplateVersionID string
}

// RunRequest is a run submission: exactly one of YAML (raw pipeline text) or
// TemplateVersionID (a template version of the project).
type RunRequest struct {
	YAML              string
	TemplateVersionID string
	Params            map[string]any
	Experiment        string
	OperationID       string // see startOnce
}

// SweepRequest starts one run per trial of a template version.
type SweepRequest struct {
	TemplateVersionID string
	Experiment        string
	Trials            []map[string]any
	OperationID       string // see startOnce
}

// templateVersion loads a template version of the project. A missing one is
// the caller's error: the version was deleted (or never existed).
func (m *Manager) templateVersion(ctx context.Context, projectID, id string) (*template.Template, error) {
	t, err := m.deps.TemplateVersions(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, pipeline.InvalidRunInput(fmt.Errorf("template version %s no longer exists", id))
	}
	return t, nil
}

// pipelineText returns the pipeline text a run starts from: the template
// version's YAML verbatim when templateVersionID is set, else yamlText.
func (m *Manager) pipelineText(ctx context.Context, projectID, yamlText, templateVersionID string) (string, error) {
	if templateVersionID == "" {
		return yamlText, nil
	}
	t, err := m.templateVersion(ctx, projectID, templateVersionID)
	if err != nil {
		return "", err
	}
	return t.YAML, nil
}

// runSource returns what a run takes from the template version it starts
// from: the storage key prefix that steps with source: local read
// (proto.Task.SourceSnapshot, "" when the version has no snapshot) and the
// version number. A raw-YAML run (no version) may not use source: local,
// because it has no snapshot to read; its number is the metadata.version its
// author wrote, if any.
func (m *Manager) runSource(ctx context.Context, projectID, templateVersionID string, pl *pipeline.Pipeline) (snapshot string, version int, err error) {
	if templateVersionID == "" {
		if pipeline.UsesSnapshot(pl) {
			return "", 0, pipeline.InvalidRunInput(pipeline.ErrLocalSourceNeedsTemplate)
		}
		return "", pl.Metadata.Version, nil
	}
	t, err := m.templateVersion(ctx, projectID, templateVersionID)
	if err != nil {
		return "", 0, err
	}
	if t.SnapshotID == "" {
		return "", t.Version, nil
	}
	return objectkey.Snapshot(projectID, t.SnapshotID), t.Version, nil
}

// StartRun is the single entry point for enqueuing a pipeline run. Both the
// HTTP API and the scheduler go through here. It creates the DB record,
// initialises step rows, enqueues the DAG, and fires OnRunStart. An error means
// there is no run; a run that cannot begin its steps is a failed run, and its
// steps say why.
func (m *Manager) StartRun(ctx context.Context, pl *pipeline.Pipeline, dag *pipeline.DAG, opts StartRunOptions) (string, error) {
	if err := m.deps.ValidatePipeline(pl); err != nil {
		return "", pipeline.InvalidRunInput(err)
	}
	for _, outcome := range []*pipeline.OnOutcome{pl.Spec.OnSuccess, pl.Spec.OnFailure} {
		if outcome == nil {
			continue
		}
		for _, action := range outcome.Notify {
			if err := m.deps.Credentials.ValidateNotificationCredential(ctx, opts.ProjectID, action.CredentialRef); err != nil {
				err = fmt.Errorf("notification credential %q: %w", action.CredentialRef, err)
				if credential.IsRefusal(err) {
					err = pipeline.InvalidRunInput(err)
				}
				return "", err
			}
		}
	}
	sourceSnapshot, version, err := m.runSource(ctx, opts.ProjectID, opts.TemplateVersionID, pl)
	if err != nil {
		return "", err
	}
	runID := opts.RunID
	if runID == "" {
		runID = uuid.NewString()
	}
	now := time.Now().UTC()
	if opts.Vars.RunStartedAt == nil {
		opts.Vars.RunStartedAt = &now
	}

	r := &run.Run{
		ID:              runID,
		ProjectID:       opts.ProjectID,
		ScheduleID:      opts.ScheduleID,
		Experiment:      opts.Experiment,
		PipelineName:    pl.Metadata.Name,
		PipelineVersion: version,
		Status:          run.StatusRunning,
		StartedAt:       now,
		ScheduledAt:     opts.Vars.ScheduledAt,
		DataIntervalEnd: opts.Vars.DataIntervalEnd,
		PipelineYAML:    opts.YAML,
		ParamsJSON:      encodeParams(opts.Params),

		TemplateVersionID: opts.TemplateVersionID,
	}
	if identity, ok := security.IdentityFromContext(ctx); ok {
		r.CreatedBy = identity.ID
	}
	if err := m.deps.RunRepo.Create(ctx, r); err != nil {
		return "", fmt.Errorf("create run: %w", err)
	}
	if m.deps.EnqueuePipelineCreated != nil {
		if err := m.deps.EnqueuePipelineCreated(ctx, r); err != nil {
			slog.Warn("mlflow export enqueue failed", "run_id", runID, "err", err)
		}
	}

	for _, s := range pl.Spec.Steps {
		if err := m.deps.StepRepo.Upsert(ctx, &run.Step{
			ProjectID: opts.ProjectID,
			RunID:     runID,
			StepName:  s.Name,
			Status:    run.StepPending,
		}); err != nil {
			slog.Warn("init step failed", "run_id", runID, "step", s.Name, "err", err)
		}
	}

	envByStep, err := m.deps.Credentials.ResolvePipelineEnv(ctx, opts.ProjectID, runID, pl)
	if err != nil {
		m.deps.Queue.FailRun(ctx, opts.ProjectID, runID, pl, err)
		return runID, nil
	}

	m.deps.Queue.Add(ctx, queue.RunInput{
		ProjectID:      opts.ProjectID,
		Pipeline:       pl,
		DAG:            dag,
		RunID:          runID,
		Vars:           opts.Vars,
		Params:         opts.Params,
		EnvByStep:      envByStep,
		SourceSnapshot: sourceSnapshot,
	})
	slog.Info("event", "type", "run.started", "run_id", runID, "pipeline", pl.Metadata.Name)

	if m.deps.OnRunStart != nil {
		go m.deps.OnRunStart(ctx, runID, pl)
	}

	return runID, nil
}

// StartSweep starts one run of the template version per trial and returns
// their run IDs in trial order; a trial's part of the operation is its index
// (startOnce). When a trial fails to start, the trials already started are
// canceled through the queue. A sweep whose context ended did not fail: the
// server is shutting down, and running the operation again continues it.
func (m *Manager) StartSweep(ctx context.Context, projectID string, req SweepRequest) ([]string, error) {
	t, err := m.templateVersion(ctx, projectID, req.TemplateVersionID)
	if err != nil {
		return nil, err
	}
	yamlText := t.YAML
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		return nil, fmt.Errorf("parse pipeline: %w", err)
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return nil, fmt.Errorf("build dag: %w", err)
	}

	runIDs := make([]string, 0, len(req.Trials))
	for i, params := range req.Trials {
		runID, err := m.startOnce(ctx, projectID, req.OperationID, strconv.Itoa(i), func(runID string) error {
			_, err := m.StartRun(ctx, pl, dag, StartRunOptions{
				RunID:             runID,
				ProjectID:         projectID,
				Experiment:        req.Experiment,
				Params:            params,
				YAML:              yamlText,
				TemplateVersionID: req.TemplateVersionID,
			})
			return err
		})
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			// Already-started trials are canceled through the queue, the
			// one path that stops their steps and finalizes the run.
			for _, id := range runIDs {
				if cerr := m.deps.Queue.Cancel(ctx, projectID, id); cerr != nil {
					slog.Warn("sweep: cancel started trial failed", "run_id", id, "err", cerr)
				}
			}
			return nil, fmt.Errorf("trial %d: %w", i, err)
		}
		runIDs = append(runIDs, runID)
	}
	return runIDs, nil
}

// StartRunFromAPI starts one run in ctx's project. It is req.OperationID's
// only run (startOnce).
func (m *Manager) StartRunFromAPI(ctx context.Context, req RunRequest) (string, error) {
	projectContext, _ := project.FromContext(ctx)
	return m.startOnce(ctx, projectContext.ID, req.OperationID, "", func(runID string) error {
		return m.startRequested(ctx, projectContext.ID, runID, req)
	})
}

func (m *Manager) startRequested(ctx context.Context, projectID, runID string, req RunRequest) error {
	yamlText, err := m.pipelineText(ctx, projectID, req.YAML, req.TemplateVersionID)
	if err != nil {
		return err
	}
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		return pipeline.InvalidRunInput(fmt.Errorf("parse: %w", err))
	}

	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return pipeline.InvalidRunInput(fmt.Errorf("build dag: %w", err))
	}

	_, err = m.StartRun(ctx, pl, dag, StartRunOptions{
		RunID:             runID,
		ProjectID:         projectID,
		Experiment:        req.Experiment,
		Params:            req.Params,
		YAML:              yamlText,
		TemplateVersionID: req.TemplateVersionID,
	})
	return err
}

// CancelRun cancels a queued or running run.
func (m *Manager) CancelRun(ctx context.Context, projectID, runID string) error {
	return m.deps.Queue.Cancel(ctx, projectID, runID)
}

// runInputs returns what a run hands its steps, read back from its record.
func runInputs(r *run.Run) (map[string]any, proto.BuiltinVars) {
	var params map[string]any
	if r.ParamsJSON != "" {
		_ = json.Unmarshal([]byte(r.ParamsJSON), &params)
	}
	return params, proto.BuiltinVars{
		ScheduledAt:     r.ScheduledAt,
		RunStartedAt:    &r.StartedAt,
		DataIntervalEnd: r.DataIntervalEnd,
	}
}

// RerunRun starts a new run with the inputs of runID, from the beginning. The
// new run is operationID's only one (startOnce).
func (m *Manager) RerunRun(ctx context.Context, projectID, runID, operationID string) (string, error) {
	return m.startOnce(ctx, projectID, operationID, "", func(newRunID string) error {
		return m.rerun(ctx, projectID, runID, newRunID)
	})
}

// rerun does not keep the schedule: a person started the new run, and it
// would use up the schedule's max_runs.
func (m *Manager) rerun(ctx context.Context, projectID, runID, newRunID string) error {
	prev, err := m.deps.RunRepo.Get(ctx, projectID, runID)
	if err != nil {
		return err
	}
	if prev == nil {
		return run.ErrNotFound
	}
	if prev.PipelineYAML == "" {
		return pipeline.InvalidRunInput(fmt.Errorf("run %q has no stored pipeline yaml", runID))
	}
	pl, err := pipeline.Parse([]byte(prev.PipelineYAML))
	if err != nil {
		return pipeline.InvalidRunInput(fmt.Errorf("parse previous run yaml: %w", err))
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return pipeline.InvalidRunInput(fmt.Errorf("build dag: %w", err))
	}
	params, vars := runInputs(prev)
	vars.RunStartedAt = nil // the new run's own
	_, err = m.StartRun(ctx, pl, dag, StartRunOptions{
		RunID:             newRunID,
		ProjectID:         prev.ProjectID,
		Experiment:        prev.Experiment,
		Params:            params,
		Vars:              vars,
		YAML:              prev.PipelineYAML,
		TemplateVersionID: prev.TemplateVersionID,
	})
	return err
}

// RetryRun continues a failed run from where it failed: its done steps stay,
// the others run again as their next attempt. If the process ends after the
// run is reopened, recovery continues it like any interrupted run.
func (m *Manager) RetryRun(ctx context.Context, projectID, runID string) error {
	reopened, err := m.deps.RunRepo.ReopenFailed(ctx, projectID, runID)
	if err != nil {
		return err
	}
	r, err := m.deps.RunRepo.Get(ctx, projectID, runID)
	if err != nil {
		return err
	}
	if r == nil {
		return run.ErrNotFound
	}
	if !reopened {
		return fmt.Errorf("the run is %s: %w", r.Status, run.ErrNotFailed)
	}
	m.continueRun(ctx, r)
	return nil
}

// servedRuns maps every run a service of the project was deployed from to
// that service's name. Such a run's files are never deleted, whatever the
// service's status: a running service reads them (its host folder on
// baremetal and docker, the next pod's download on k8s), and Restart deploys
// the same run again.
func (m *Manager) servedRuns(ctx context.Context, projectID string) (map[string]string, error) {
	services, err := m.deps.ServingRepo.List(ctx, projectID, 0, 0)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	served := make(map[string]string, len(services))
	for _, svc := range services {
		if svc.RunID != "" {
			served[svc.RunID] = svc.Name
		}
	}
	return served, nil
}

// DeleteRunFiles deletes rel inside a run's stored files (a file or a
// folder; "" is all of them). The run, its logs and its metrics stay. A run
// that has not ended or that a service uses is refused with a
// storage.InUseError; files whose run is gone are deleted. found is false
// when there is nothing at rel.
func (m *Manager) DeleteRunFiles(ctx context.Context, projectID, runID, rel string) (found bool, err error) {
	served, err := m.servedRuns(ctx, projectID)
	if err != nil {
		return false, err
	}
	if service, ok := served[runID]; ok {
		return false, &storage.InUseError{Reason: fmt.Sprintf("service %q was deployed from this run; delete the service or deploy another run first", service)}
	}
	r, err := m.deps.RunRepo.Get(ctx, projectID, runID)
	if err != nil {
		return false, err
	}
	if r != nil && r.Status == run.StatusRunning {
		return false, &storage.InUseError{Reason: "the run has not ended; cancel it or wait until it ends"}
	}
	return m.deps.DeleteFiles(ctx, objectkey.Run(projectID, runID)+rel)
}

// DeleteRunWithArtifacts deletes the run record and then its artifacts and
// workspace. The DB row goes first: it's the authoritative reference, and
// losing it after a successful artifact delete would just mean a 404 on a
// run that's genuinely gone. A failed object or workspace delete after the
// row is gone is logged and left for project delete, which removes the
// project's prefixes (docs/playbooks/backend/deletion.md).
func (m *Manager) DeleteRunWithArtifacts(ctx context.Context, projectID, runID string) error {
	if err := m.deps.RunDeleter.DeleteRun(ctx, projectID, runID); err != nil {
		return err
	}
	if _, err := m.deps.DeleteFiles(ctx, objectkey.Run(projectID, runID)); err != nil {
		slog.Warn("delete artifacts failed", "run_id", runID, "err", err)
	}
	if err := m.deps.DeleteWorkspace(m.deps.OutputDir, projectID, runID); err != nil {
		slog.Warn("delete run workspace failed", "run_id", runID, "err", err)
	}
	return nil
}

// DeleteRunsWithArtifacts is the batch variant of DeleteRunWithArtifacts.
func (m *Manager) DeleteRunsWithArtifacts(ctx context.Context, projectID string, runIDs []string) error {
	if err := m.deps.RunDeleter.DeleteRuns(ctx, projectID, runIDs); err != nil {
		return err
	}
	for _, runID := range runIDs {
		if _, err := m.deps.DeleteFiles(ctx, objectkey.Run(projectID, runID)); err != nil {
			slog.Warn("delete artifacts failed", "run_id", runID, "err", err)
		}
		if err := m.deps.DeleteWorkspace(m.deps.OutputDir, projectID, runID); err != nil {
			slog.Warn("delete run workspace failed", "run_id", runID, "err", err)
		}
	}
	return nil
}
