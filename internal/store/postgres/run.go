package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/listsql"
)

type runRepo struct{ sqlxadapter.Source }

func NewRunRepo(exec *dbstore.Executor[*sqlx.DB], source string) run.Repository {
	return &runRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const pgRunSelectCols = `project_id, id, name, schedule_id, experiment, pipeline_name, pipeline_version, status, started_at, ended_at, scheduled_at, data_interval_end, pipeline_yaml, params_json, created_by, template_version_id, ` + listsql.RunNames

func (r *runRepo) Create(ctx context.Context, row *run.Run) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.NamedExecContext(ctx,
			`INSERT INTO runs (project_id, id, name, schedule_id, experiment, pipeline_name, pipeline_version, status, started_at, scheduled_at, data_interval_end, pipeline_yaml, params_json, created_by, template_version_id)
			 VALUES (:project_id, :id, :name, :schedule_id, :experiment, :pipeline_name, :pipeline_version, :status, :started_at, :scheduled_at, :data_interval_end, :pipeline_yaml, :params_json, :created_by, :template_version_id)`,
			row)
		if store.IsUniqueViolation(err) {
			return run.ErrIDTaken
		}
		return err
	})
}

func (r *runRepo) Get(ctx context.Context, projectID, id string) (*run.Run, error) {
	var v run.Run
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + pgRunSelectCols + ` FROM runs WHERE project_id=? AND id=?`)
		return db.GetContext(ctx, &v, q, projectID, id)
	})
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *runRepo) List(ctx context.Context, projectID string, f run.RunFilter) (listing.Page[*run.Run], error) {
	where := listsql.InProject(projectID).Equal("experiment", f.Experiment).Equal("pipeline_name", f.PipelineName).
		Equal("schedule_id", f.ScheduleID).Equal("status", f.Status)
	return listsql.Read[*run.Run](ctx, r, listsql.Runs, pgRunSelectCols, where, f.Query)
}

func (r *runRepo) ListTerminalBefore(ctx context.Context, projectID string, cutoff time.Time) ([]*run.Run, error) {
	var out []*run.Run
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + pgRunSelectCols + ` FROM runs
			 WHERE project_id=? AND ended_at IS NOT NULL AND ended_at<?
			   AND status<>'running'
			 ORDER BY ended_at ASC`)
		return db.SelectContext(ctx, &out, q, projectID, cutoff)
	})
	if out == nil {
		out = []*run.Run{}
	}
	return out, err
}

func (r *runRepo) ListExperiments(ctx context.Context, projectID string, f run.ExperimentFilter) (listing.Page[run.ExperimentSummary], error) {
	experiments, where := listsql.Experiments(projectID, f.PipelineName, "CAST(MAX(started_at) AS TEXT)")
	return listsql.Read[run.ExperimentSummary](ctx, r, experiments, "*", where, f.Query)
}

func (r *runRepo) ListPipelines(ctx context.Context, projectID, status string, q listing.Query) (listing.Page[run.PipelineSummary], error) {
	pipelines, where := listsql.Pipelines(projectID, status, "CAST(MAX(started_at) AS TEXT)")
	return listsql.Read[run.PipelineSummary](ctx, r, pipelines, "*", where, q)
}

func (r *runRepo) Rename(ctx context.Context, projectID, id, name string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`UPDATE runs SET name=? WHERE project_id=? AND id=?`), name, projectID, id)
		return err
	})
}

func (r *runRepo) FinalizeStatusCAS(ctx context.Context, projectID, id, to string, endedAt *time.Time) (bool, error) {
	var affected int64
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE runs SET status=?, ended_at=? WHERE project_id=? AND id=? AND status NOT IN ('success', 'failed', 'canceled')`)
		res, err := db.ExecContext(ctx, q, to, endedAt, projectID, id)
		if err != nil {
			return err
		}
		affected, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

func (r *runRepo) ReopenFailed(ctx context.Context, projectID, id string) (bool, error) {
	var applied bool
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		tx, err := db.BeginTxx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		res, err := tx.ExecContext(ctx,
			tx.Rebind(`UPDATE runs SET status='running', ended_at=NULL WHERE project_id=? AND id=? AND status='failed'`),
			projectID, id)
		if err != nil {
			return err
		}
		reopened, err := res.RowsAffected()
		if err != nil || reopened == 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			tx.Rebind(`UPDATE steps SET status='pending', started_at=NULL, ended_at=NULL, error='' WHERE project_id=? AND run_id=? AND status<>'done'`),
			projectID, id); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}

func (r *runRepo) Delete(ctx context.Context, projectID, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM runs WHERE project_id=? AND id=?`)
		_, err := db.ExecContext(ctx, q, projectID, id)
		return err
	})
}

func (r *runRepo) GetLatestSuccessful(ctx context.Context, projectID, pipelineName string) (*run.Run, error) {
	var v run.Run
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + pgRunSelectCols +
			` FROM runs WHERE project_id=? AND pipeline_name=? AND status='success' ORDER BY started_at DESC LIMIT 1`)
		return db.GetContext(ctx, &v, q, projectID, pipelineName)
	})
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}
