package runlifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"github.com/loykin/piper/pkg/pipeline"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/template"
)

func genRunID() string { return uuid.NewString() }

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

// runWorkspaceDir returns the Workspace root for a run (docs/playbooks/backend/storage.md
// "Workspace vs. Artifact Repository"): OutputDir/<runID>. Per-step execution
// and logs live under <step> subdirectories of this path — see runner.go's
// stepOutputDir, the directory a Command step actually executes in and the
// one uploadOutputs later reads "outputs:" files from.
func runWorkspaceDir(outputDirBase, runID string) string {
	return filepath.Join(outputDirBase, runID)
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
	Vars              proto.BuiltinVars
	Experiment        string
}

// SweepRequest starts one run per trial, from exactly one of YAML or
// TemplateVersionID.
type SweepRequest struct {
	YAML              string
	TemplateVersionID string
	Experiment        string
	Trials            []map[string]any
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

// sourceSnapshot returns the storage key prefix that steps with source:
// local read (proto.Task.SourceSnapshot): the run's template version's
// snapshot, or "" when the version has none. A raw-YAML run (no version)
// may not use source: local, because it has no snapshot to read.
func (m *Manager) sourceSnapshot(ctx context.Context, projectID, templateVersionID string, pl *pipeline.Pipeline) (string, error) {
	if templateVersionID == "" {
		if pipeline.UsesSnapshot(pl) {
			return "", pipeline.InvalidRunInput(pipeline.ErrLocalSourceNeedsTemplate)
		}
		return "", nil
	}
	t, err := m.templateVersion(ctx, projectID, templateVersionID)
	if err != nil {
		return "", err
	}
	if t.SnapshotID == "" {
		return "", nil
	}
	return template.SnapshotPrefix(t.SnapshotID), nil
}

// StartRun is the single entry point for enqueuing a pipeline run. Both the
// HTTP API and the scheduler go through here. It creates the DB record,
// initialises step rows, enqueues the DAG, and fires OnRunStart.
func (m *Manager) StartRun(ctx context.Context, pl *pipeline.Pipeline, dag *pipeline.DAG, opts StartRunOptions) (string, error) {
	if err := pipeline.ValidateRuntime(pl, m.deps.RuntimeType); err != nil {
		return "", err
	}
	for _, outcome := range []*pipeline.OnOutcome{pl.Spec.OnSuccess, pl.Spec.OnFailure} {
		if outcome == nil {
			continue
		}
		for _, action := range outcome.Notify {
			if err := m.deps.Credentials.ValidateNotificationCredential(ctx, opts.ProjectID, action.CredentialRef); err != nil {
				return "", fmt.Errorf("notification credential %q: %w", action.CredentialRef, err)
			}
		}
	}
	sourceSnapshot, err := m.sourceSnapshot(ctx, opts.ProjectID, opts.TemplateVersionID, pl)
	if err != nil {
		return "", err
	}
	runID := opts.RunID
	if runID == "" {
		runID = genRunID()
	}
	outputDir := runWorkspaceDir(m.deps.OutputDir, runID)
	now := time.Now().UTC()
	if opts.Vars.RunStartedAt == nil {
		opts.Vars.RunStartedAt = &now
	}

	r := &run.Run{
		ID:             runID,
		ProjectID:      opts.ProjectID,
		ScheduleID:     opts.ScheduleID,
		Experiment:     opts.Experiment,
		PipelineName:   pl.Metadata.Name,
		Status:         run.StatusRunning,
		StartedAt:      now,
		ScheduledAt:    opts.Vars.ScheduledAt,
		PipelineYAML:   opts.YAML,
		ParamsJSON:     encodeParams(opts.Params),
		StorageBackend: m.deps.StorageIdentity,

		TemplateVersionID: opts.TemplateVersionID,
	}
	if identity, ok := security.IdentityFromContext(ctx); ok {
		r.CreatedBy = identity.ID
	}
	if err := m.deps.RunRepo.Create(ctx, r); err != nil {
		return "", fmt.Errorf("create run: %w", err)
	}
	if m.deps.EnqueuePipelineCreated != nil {
		if err := m.deps.EnqueuePipelineCreated(ctx, r, pl.Metadata.Version); err != nil {
			slog.Warn("mlflow export enqueue failed", "run_id", runID, "err", err)
		}
	}

	for _, s := range pl.Spec.Steps {
		if err := m.deps.StepRepo.Upsert(ctx, &run.Step{
			ProjectID: opts.ProjectID,
			RunID:     runID,
			StepName:  s.Name,
			Status:    "pending",
		}); err != nil {
			slog.Warn("init step failed", "run_id", runID, "step", s.Name, "err", err)
		}
	}

	envByStep, err := m.deps.Credentials.ResolvePipelineEnv(ctx, opts.ProjectID, runID, pl)
	if err != nil {
		now := time.Now().UTC()
		_ = m.deps.RunRepo.UpdateStatus(ctx, opts.ProjectID, runID, run.StatusFailed, &now)
		return "", err
	}

	m.deps.Queue.Add(ctx, queue.RunInput{
		ProjectID:      opts.ProjectID,
		Pipeline:       pl,
		DAG:            dag,
		RunID:          runID,
		OutputDir:      outputDir,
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

// StartSweep submits multiple runs from one pipeline with different params.
// When a trial fails to start, the trials already started are canceled
// through the queue.
func (m *Manager) StartSweep(ctx context.Context, projectID string, req SweepRequest) (run.SweepResponse, error) {
	yamlText, err := m.pipelineText(ctx, projectID, req.YAML, req.TemplateVersionID)
	if err != nil {
		return run.SweepResponse{}, err
	}
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		return run.SweepResponse{}, fmt.Errorf("parse pipeline: %w", err)
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return run.SweepResponse{}, fmt.Errorf("build dag: %w", err)
	}

	runIDs := make([]string, 0, len(req.Trials))
	for i, params := range req.Trials {
		runID, err := m.StartRun(ctx, pl, dag, StartRunOptions{
			ProjectID:         projectID,
			Experiment:        req.Experiment,
			Params:            params,
			YAML:              yamlText,
			TemplateVersionID: req.TemplateVersionID,
		})
		if err != nil {
			// Already-started trials are canceled through the queue, the
			// one path that stops their steps and finalizes the run.
			for _, id := range runIDs {
				if cerr := m.deps.Queue.Cancel(ctx, projectID, id); cerr != nil {
					slog.Warn("sweep: cancel started trial failed", "run_id", id, "err", cerr)
				}
			}
			return run.SweepResponse{}, fmt.Errorf("trial %d: %w", i, err)
		}
		runIDs = append(runIDs, runID)
	}
	return run.SweepResponse{Experiment: req.Experiment, RunIDs: runIDs}, nil
}

// StartRunFromAPI handles creating a run from the HTTP API, including
// future-scheduled runs and immediate dispatch.
func (m *Manager) StartRunFromAPI(ctx context.Context, req RunRequest) (string, error) {
	return m.StartRunFromAPIWithID(ctx, "", req)
}

func (m *Manager) StartRunFromAPIWithID(ctx context.Context, runID string, req RunRequest) (string, error) {
	projectContext, _ := project.FromContext(ctx)

	yamlText, err := m.pipelineText(ctx, projectContext.ID, req.YAML, req.TemplateVersionID)
	if err != nil {
		return "", err
	}
	pl, err := pipeline.Parse([]byte(yamlText))
	if err != nil {
		return "", fmt.Errorf("parse: %w", err)
	}

	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return "", fmt.Errorf("build dag: %w", err)
	}

	// Future-scheduled runs are stored but not enqueued yet.
	now := time.Now().UTC()
	vars := req.Vars
	if vars.ScheduledAt != nil && vars.ScheduledAt.After(now) {
		if _, err := m.sourceSnapshot(ctx, projectContext.ID, req.TemplateVersionID, pl); err != nil {
			return "", err
		}
		if runID == "" {
			runID = genRunID()
		}
		newRun := &run.Run{
			ID:                runID,
			ProjectID:         projectContext.ID,
			Experiment:        req.Experiment,
			PipelineName:      pl.Metadata.Name,
			Status:            run.StatusScheduled,
			StartedAt:         now,
			ScheduledAt:       vars.ScheduledAt,
			PipelineYAML:      yamlText,
			ParamsJSON:        encodeParams(req.Params),
			StorageBackend:    m.deps.StorageIdentity,
			TemplateVersionID: req.TemplateVersionID,
		}
		if identity, ok := security.IdentityFromContext(ctx); ok {
			newRun.CreatedBy = identity.ID
		}
		if err := m.deps.RunRepo.Create(ctx, newRun); err != nil {
			return "", err
		}
		if m.deps.EnqueuePipelineCreated != nil {
			if err := m.deps.EnqueuePipelineCreated(ctx, newRun, pl.Metadata.Version); err != nil {
				slog.Warn("mlflow export enqueue failed", "run_id", runID, "err", err)
			}
		}
		return runID, nil
	}

	return m.StartRun(ctx, pl, dag, StartRunOptions{
		RunID:             runID,
		ProjectID:         projectContext.ID,
		Experiment:        req.Experiment,
		Params:            req.Params,
		Vars:              vars,
		YAML:              yamlText,
		TemplateVersionID: req.TemplateVersionID,
	})
}

// SubmitRun is the idempotency-aware entry point used by the Member client
// boundary (docs/design/federation.md): when idempotencyKey is set and a submission
// repository is configured, a replayed request with the same key+payload
// returns the original run instead of creating a duplicate.
func (m *Manager) SubmitRun(ctx context.Context, projectID, idempotencyKey string, req RunRequest) (string, error) {
	if idempotencyKey == "" || m.deps.SubmissionRepo == nil {
		return m.StartRunFromAPI(ctx, req)
	}

	m.submissionMu.Lock()
	defer m.submissionMu.Unlock()
	payload, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("encode idempotent submission: %w", err)
	}
	sum := sha256.Sum256(payload)
	requestHash := base64.RawURLEncoding.EncodeToString(sum[:])
	submission, _, err := m.deps.SubmissionRepo.Claim(ctx, &run.Submission{
		ProjectID: projectID, Key: idempotencyKey, RequestHash: requestHash,
		RunID: genRunID(), CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		return "", err
	}
	if submission.RequestHash != requestHash {
		return "", fmt.Errorf("idempotency key was already used for a different Run request")
	}
	if existing, err := m.deps.RunRepo.Get(ctx, projectID, submission.RunID); err != nil {
		return "", err
	} else if existing != nil {
		return submission.RunID, nil
	}
	runID, err := m.StartRunFromAPIWithID(ctx, submission.RunID, req)
	if err != nil {
		if existing, getErr := m.deps.RunRepo.Get(ctx, projectID, submission.RunID); getErr == nil && existing == nil {
			_ = m.deps.SubmissionRepo.Delete(ctx, projectID, idempotencyKey)
		}
		return "", err
	}
	return runID, nil
}

// CancelRun cancels a queued or running run.
func (m *Manager) CancelRun(ctx context.Context, runID string) error {
	projectContext, _ := project.FromContext(ctx)
	return m.deps.Queue.Cancel(ctx, projectContext.ID, runID)
}

// RerunRun re-executes a run, optionally limiting to failed steps only.
func (m *Manager) RerunRun(ctx context.Context, runID string, failedOnly bool) (string, error) {
	projectContext, _ := project.FromContext(ctx)
	prev, err := m.deps.RunRepo.Get(ctx, projectContext.ID, runID)
	if err != nil || prev == nil {
		return "", fmt.Errorf("run %q not found", runID)
	}
	if prev.PipelineYAML == "" {
		return "", fmt.Errorf("run %q has no stored pipeline yaml", runID)
	}
	var params map[string]any
	if prev.ParamsJSON != "" {
		_ = json.Unmarshal([]byte(prev.ParamsJSON), &params)
	}
	pl, err := pipeline.Parse([]byte(prev.PipelineYAML))
	if err != nil {
		return "", fmt.Errorf("parse previous run yaml: %w", err)
	}
	if failedOnly {
		steps, err := m.deps.StepRepo.List(ctx, projectContext.ID, runID)
		if err != nil {
			return "", err
		}
		failed := map[string]bool{}
		for _, s := range steps {
			if s.Status == "failed" {
				failed[s.StepName] = true
			}
		}
		if len(failed) == 0 {
			return "", fmt.Errorf("run %q has no failed steps", runID)
		}
		var filtered []pipeline.Step
		for _, s := range pl.Spec.Steps {
			if failed[s.Name] {
				s.DependsOn = nil
				filtered = append(filtered, s)
			}
		}
		pl.Spec.Steps = filtered
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		return "", fmt.Errorf("build dag: %w", err)
	}
	return m.StartRun(ctx, pl, dag, StartRunOptions{
		ProjectID:         prev.ProjectID,
		Params:            params,
		YAML:              prev.PipelineYAML,
		TemplateVersionID: prev.TemplateVersionID,
	})
}

// RetryStep retries a single failed step within a run.
func (m *Manager) RetryStep(ctx context.Context, runID, stepName string) (string, error) {
	projectContext, _ := project.FromContext(ctx)
	prev, err := m.deps.RunRepo.Get(ctx, projectContext.ID, runID)
	if err != nil || prev == nil {
		return "", fmt.Errorf("run %q not found", runID)
	}
	steps, err := m.deps.StepRepo.List(ctx, projectContext.ID, runID)
	if err != nil {
		return "", err
	}
	foundFailed := false
	for _, s := range steps {
		if s.StepName == stepName && s.Status == "failed" {
			foundFailed = true
			break
		}
	}
	if !foundFailed {
		return "", fmt.Errorf("step %q is not failed in run %q", stepName, runID)
	}
	if prev.PipelineYAML == "" {
		return "", fmt.Errorf("run %q has no stored pipeline yaml", runID)
	}
	var params map[string]any
	if prev.ParamsJSON != "" {
		_ = json.Unmarshal([]byte(prev.ParamsJSON), &params)
	}
	pl, err := pipeline.Parse([]byte(prev.PipelineYAML))
	if err != nil {
		return "", fmt.Errorf("parse previous run yaml: %w", err)
	}
	for _, s := range pl.Spec.Steps {
		if s.Name == stepName {
			s.DependsOn = nil
			pl.Spec.Steps = []pipeline.Step{s}
			dag, err := pipeline.BuildDAG(pl)
			if err != nil {
				return "", fmt.Errorf("build dag: %w", err)
			}
			return m.StartRun(ctx, pl, dag, StartRunOptions{ProjectID: prev.ProjectID, Params: params, YAML: prev.PipelineYAML, TemplateVersionID: prev.TemplateVersionID})
		}
	}
	return "", fmt.Errorf("step %q not found in pipeline yaml", stepName)
}

// DeleteRunWithArtifacts deletes the run record and then its artifacts.
// The DB row goes first: it's the authoritative reference, and losing it
// after a successful artifact delete would just mean a 404 on a run that's
// genuinely gone. Doing it the other way — as this used to — risked the
// opposite: an artifact-delete failure left the DB row erased anyway, so the
// artifacts became permanently unreachable orphans (nothing left pointing at
// them). cleanupOrphanArtifacts (piper.go) sweeps up whatever this order
// still misses (e.g. a crash between the two steps).
func (m *Manager) DeleteRunWithArtifacts(ctx context.Context, runID string) error {
	projectContext, _ := project.FromContext(ctx)
	if err := m.deps.RunDeleter.DeleteRun(ctx, projectContext.ID, runID); err != nil {
		return err
	}
	if err := m.deps.DeleteArtifacts(ctx, m.deps.Store, runID); err != nil {
		slog.Warn("delete artifacts failed", "run_id", runID, "err", err)
	}
	if err := m.deps.DeleteWorkspace(m.deps.OutputDir, runID); err != nil {
		slog.Warn("delete run workspace failed", "run_id", runID, "err", err)
	}
	return nil
}

// DeleteRunsWithArtifacts is the batch variant of DeleteRunWithArtifacts.
func (m *Manager) DeleteRunsWithArtifacts(ctx context.Context, runIDs []string) error {
	projectContext, _ := project.FromContext(ctx)
	if err := m.deps.RunDeleter.DeleteRuns(ctx, projectContext.ID, runIDs); err != nil {
		return err
	}
	for _, runID := range runIDs {
		if err := m.deps.DeleteArtifacts(ctx, m.deps.Store, runID); err != nil {
			slog.Warn("delete artifacts failed", "run_id", runID, "err", err)
		}
		if err := m.deps.DeleteWorkspace(m.deps.OutputDir, runID); err != nil {
			slog.Warn("delete run workspace failed", "run_id", runID, "err", err)
		}
	}
	return nil
}
