// Package execstore holds the execution plane's repositories over the
// execution database. Only the execution plane opens it
// (docs/design/control-execution-split.md §2).
package execstore

import (
	"context"

	"github.com/jmoiron/sqlx"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/integration/outbox"
	"github.com/loykin/piper/internal/metricstore"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/postgres"
	"github.com/loykin/piper/internal/store/sqlite"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

// Repos holds the execution plane's repositories. Only the execution plane
// receives it.
type Repos struct {
	Project           project.ExecutionRepository
	Run               run.Repository
	ProjectMutation   projectclient.MutationRepository
	Step              run.StepRepository
	Schedule          schedule.Repository
	AlertRule         alerting.Repository
	Credential        credential.Repository
	Serving           serving.Repository
	TensorBoard       tensorboard.Repository
	Notebook          notebook.Repository
	NotebookVolume    notebook.VolumeRepository
	NotebookExecution execution.Repository
	PipelineTemplate  template.Repository
	RunRequest        runrequest.Repository
	ExperimentChart   experimentchart.Repository
	Mlflow            mlflow.Repository
	Outbox            outbox.Repository
	// Stats is the built-in database backend for logs and metrics
	// (internal/statsstore). The execution plane opens the statsstore.Store over it.
	Stats *metricstore.DB
	store.Conn
}

// Open opens and migrates the execution plane's database.
func Open(cfg store.DBConfig) (*Repos, error) {
	c, err := store.Open(cfg, store.PlaneExecution)
	if err != nil {
		return nil, err
	}
	exec, src := c.Executor(), store.PrimarySource
	if c.Driver() == "postgres" {
		return &Repos{
			Project:           postgres.NewProjectRepo(exec, src),
			Run:               postgres.NewRunRepo(exec, src),
			ProjectMutation:   postgres.NewProjectMutationRepo(exec, src),
			Step:              postgres.NewStepRepo(exec, src),
			Schedule:          postgres.NewScheduleRepo(exec, src),
			AlertRule:         postgres.NewAlertRuleRepo(exec, src),
			Credential:        postgres.NewCredentialRepo(exec, src),
			Serving:           postgres.NewServingRepo(exec, src),
			TensorBoard:       postgres.NewTensorBoardRepo(exec, src),
			Notebook:          postgres.NewNotebookRepo(exec, src),
			NotebookVolume:    postgres.NewNotebookVolumeRepo(exec, src),
			NotebookExecution: postgres.NewNotebookExecutionRepo(exec, src),
			PipelineTemplate:  postgres.NewPipelineRepo(exec, src),
			RunRequest:        postgres.NewRunRequestRepo(exec, src),
			ExperimentChart:   postgres.NewExperimentChartRepo(exec, src),
			Mlflow:            postgres.NewMlflowRepo(exec, src),
			Outbox:            postgres.NewOutboxRepo(exec, src),
			Stats:             metricstore.New(exec, src, "postgres"),
			Conn:              c,
		}, nil
	}
	return &Repos{
		Project:           sqlite.NewProjectRepo(exec, src),
		Run:               sqlite.NewRunRepo(exec, src),
		ProjectMutation:   sqlite.NewProjectMutationRepo(exec, src),
		Step:              sqlite.NewStepRepo(exec, src),
		Schedule:          sqlite.NewScheduleRepo(exec, src),
		AlertRule:         sqlite.NewAlertRuleRepo(exec, src),
		Credential:        sqlite.NewCredentialRepo(exec, src),
		Serving:           sqlite.NewServingRepo(exec, src),
		TensorBoard:       sqlite.NewTensorBoardRepo(exec, src),
		Notebook:          sqlite.NewNotebookRepo(exec, src),
		NotebookVolume:    sqlite.NewNotebookVolumeRepo(exec, src),
		NotebookExecution: sqlite.NewNotebookExecutionRepo(exec, src),
		PipelineTemplate:  sqlite.NewPipelineRepo(exec, src),
		RunRequest:        sqlite.NewRunRequestRepo(exec, src),
		ExperimentChart:   sqlite.NewExperimentChartRepo(exec, src),
		Mlflow:            sqlite.NewMlflowRepo(exec, src),
		Outbox:            sqlite.NewOutboxRepo(exec, src),
		Stats:             metricstore.New(exec, src, "sqlite"),
		Conn:              c,
	}, nil
}

// DeleteRun removes a run and all its steps atomically. Metrics have their
// own retention lifecycle and deliberately survive run deletion.
func (r *Repos) DeleteRun(ctx context.Context, projectID, id string) error {
	db := r.SQLX()
	return sqlxadapter.RunTx(r.Executor(), ctx, store.PrimarySource, func(ctx context.Context, tx *sqlx.Tx) error {
		for _, q := range []string{
			db.Rebind(`DELETE FROM steps WHERE project_id=? AND run_id=?`),
			db.Rebind(`DELETE FROM runs WHERE project_id=? AND id=?`),
		} {
			if _, err := tx.ExecContext(ctx, q, projectID, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteRuns removes multiple runs and their steps atomically. Stats survive.
func (r *Repos) DeleteRuns(ctx context.Context, projectID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	db := r.SQLX()
	return sqlxadapter.RunTx(r.Executor(), ctx, store.PrimarySource, func(ctx context.Context, tx *sqlx.Tx) error {
		for _, q := range []string{
			`DELETE FROM steps WHERE project_id=? AND run_id IN (?)`,
			`DELETE FROM runs WHERE project_id=? AND id IN (?)`,
		} {
			query, args, err := sqlx.In(q, projectID, ids)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, db.Rebind(query), args...); err != nil {
				return err
			}
		}
		return nil
	})
}
