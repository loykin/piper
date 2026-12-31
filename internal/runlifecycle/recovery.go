package runlifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/queue"
)

// HandleRunSuccess is called (in a goroutine, via Queue.OnRunSuccess) when a
// queued run completes successfully. It triggers on_success.deploy if
// configured in the pipeline spec.
func (m *Manager) HandleRunSuccess(ctx context.Context, runID string, pl *pipeline.Pipeline) {
	if pl.Spec.OnSuccess == nil || pl.Spec.OnSuccess.Deploy == nil {
		return
	}
	trigger := pl.Spec.OnSuccess.Deploy
	projectContext, _ := project.FromContext(ctx)
	svc, err := m.deps.ServingRepo.Get(ctx, projectContext.ID, trigger.Service)
	if err != nil || svc == nil {
		return
	}
	if svc.YAML == "" {
		return
	}
	// Re-deploy the stored YAML unchanged, pinned to the run that just
	// finished (overview A3).
	if _, err := m.deps.DeployService(ctx, projectContext.ID, []byte(svc.YAML), runID); err != nil {
		slog.Warn("auto-deploy on run success failed", "run_id", runID, "service", trigger.Service, "err", err)
	}
}

// ListRunsAcrossProjects lists runs matching filter across every project.
func (m *Manager) ListRunsAcrossProjects(ctx context.Context, filter run.RunFilter) ([]*run.Run, error) {
	projects, err := m.deps.ProjectRepo.List(ctx)
	if err != nil {
		return nil, err
	}
	var runs []*run.Run
	for _, projectRecord := range projects {
		projectRuns, err := m.deps.RunRepo.List(ctx, projectRecord.ID, filter)
		if err != nil {
			return nil, err
		}
		runs = append(runs, projectRuns.Items...)
	}
	return runs, nil
}

// RecoverInterruptedRuns continues the DB-"running" runs the in-memory queue
// does not have: after a server restart, and in the periodic reconcile pass
// (execplane's recoverLoop), which leaves the runs the queue tracks alone.
func (m *Manager) RecoverInterruptedRuns(ctx context.Context) {
	runs, err := m.ListRunsAcrossProjects(ctx, run.RunFilter{Status: run.StatusRunning})
	if err != nil {
		slog.Warn("recover running runs failed", "err", err)
		return
	}
	for _, r := range runs {
		if !m.deps.Queue.IsTracking(r.ID) {
			m.continueRun(ctx, r)
		}
	}
}

// continueRun hands a running run the queue does not have to the queue, with
// its steps as their rows say: after a restart, and for a retry. A run that
// cannot continue ends failed, with the cause on its unfinished steps.
func (m *Manager) continueRun(ctx context.Context, r *run.Run) {
	fail := func(pl *pipeline.Pipeline, cause error) {
		slog.Warn("continue run failed", "run_id", r.ID, "err", cause)
		m.deps.Queue.FailRun(ctx, r.ProjectID, r.ID, pl, fmt.Errorf("the run could not continue: %w", cause))
	}
	if r.PipelineYAML == "" {
		fail(&pipeline.Pipeline{}, errors.New("the run has no pipeline YAML"))
		return
	}
	pl, err := pipeline.Parse([]byte(r.PipelineYAML))
	if err != nil {
		fail(&pipeline.Pipeline{}, fmt.Errorf("parse pipeline: %w", err))
		return
	}
	dag, err := pipeline.BuildDAG(pl)
	if err != nil {
		fail(pl, fmt.Errorf("build dag: %w", err))
		return
	}
	steps, err := m.deps.StepRepo.List(ctx, r.ProjectID, r.ID)
	if err != nil {
		// Without its rows every step would run again, the done ones too.
		// The run stays running for the next reconcile pass.
		slog.Warn("continue run: list steps failed", "run_id", r.ID, "err", err)
		return
	}
	recovered := make([]queue.RecoveredStep, 0, len(steps))
	for _, s := range steps {
		recovered = append(recovered, queue.RecoveredStep{Name: s.StepName, Status: s.Status, StartedAt: s.StartedAt, Attempts: s.Attempts})
	}
	envByStep, err := m.deps.Credentials.ResolvePipelineEnv(ctx, r.ProjectID, r.ID, pl)
	if err != nil {
		fail(pl, err)
		return
	}
	sourceSnapshot, _, err := m.runSource(ctx, r.ProjectID, r.TemplateVersionID, pl)
	if err != nil {
		fail(pl, err)
		return
	}
	params, vars := runInputs(r)
	m.deps.Queue.Recover(ctx, queue.RunInput{
		ProjectID:      r.ProjectID,
		Pipeline:       pl,
		DAG:            dag,
		RunID:          r.ID,
		Vars:           vars,
		Params:         params,
		EnvByStep:      envByStep,
		SourceSnapshot: sourceSnapshot,
	}, recovered)
}
