package postgres

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/store"
)

type runRepo struct{ sqlxadapter.Source }

func NewRunRepo(exec *dbstore.Executor[*sqlx.DB], source string) run.Repository {
	return &runRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const pgRunSelectCols = `project_id, id, name, schedule_id, experiment, pipeline_name, pipeline_version, status, started_at, ended_at, scheduled_at, data_interval_end, pipeline_yaml, params_json, created_by, template_version_id`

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

func runWhere(projectID string, filter run.RunFilter) (string, []any) {
	where := []string{"project_id=?"}
	args := []any{projectID}
	if filter.Experiment != "" {
		where = append(where, "experiment=?")
		args = append(args, filter.Experiment)
	}
	if filter.PipelineName != "" {
		where = append(where, "pipeline_name=?")
		args = append(args, filter.PipelineName)
	}
	if filter.ScheduleID != "" {
		where = append(where, "schedule_id=?")
		args = append(args, filter.ScheduleID)
	}
	if filter.Status != "" {
		where = append(where, "status=?")
		args = append(args, filter.Status)
	}
	return strings.Join(where, " AND "), args
}

func (r *runRepo) List(ctx context.Context, projectID string, filter run.RunFilter) ([]*run.Run, error) {
	where, args := runWhere(projectID, filter)
	query := `SELECT ` + pgRunSelectCols + ` FROM runs WHERE ` + where + ` ORDER BY started_at DESC, id DESC`
	if filter.Limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, filter.Limit, filter.Offset)
	}

	var out []*run.Run
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	if out == nil {
		out = []*run.Run{}
	}
	return out, err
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

func (r *runRepo) Count(ctx context.Context, projectID string, filter run.RunFilter) (int, error) {
	where, args := runWhere(projectID, filter)
	query := `SELECT COUNT(*) FROM runs WHERE ` + where
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &count, db.Rebind(query), args...)
	})
	return count, err
}

func (r *runRepo) ListExperiments(ctx context.Context, projectID string, filter run.ExperimentFilter) ([]run.ExperimentSummary, int, error) {
	where := []string{"project_id=?", "experiment<>''"}
	args := []any{projectID}
	if filter.Name != "" {
		where = append(where, "experiment ILIKE ?")
		args = append(args, "%"+filter.Name+"%")
	}
	if filter.PipelineName != "" {
		where = append(where, "pipeline_name=?")
		args = append(args, filter.PipelineName)
	}
	clause := strings.Join(where, " AND ")
	query := `SELECT experiment AS name, COUNT(*) AS runs,
	SUM(CASE WHEN status='success' THEN 1 ELSE 0 END) AS success,
	SUM(CASE WHEN status='failed' THEN 1 ELSE 0 END) AS failed,
	SUM(CASE WHEN status='running' THEN 1 ELSE 0 END) AS running,
	CAST(MAX(started_at) AS TEXT) AS latest
	FROM runs WHERE ` + clause + ` GROUP BY experiment ORDER BY latest DESC, experiment ASC`
	queryArgs := append([]any(nil), args...)
	if filter.Limit > 0 {
		query += " LIMIT ? OFFSET ?"
		queryArgs = append(queryArgs, filter.Limit, filter.Offset)
	}
	countQuery := `SELECT COUNT(*) FROM (SELECT experiment FROM runs WHERE ` + clause + ` GROUP BY experiment) grouped_experiments`
	var out []run.ExperimentSummary
	var total int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		if err := db.SelectContext(ctx, &out, db.Rebind(query), queryArgs...); err != nil {
			return err
		}
		return db.GetContext(ctx, &total, db.Rebind(countQuery), args...)
	})
	if out == nil {
		out = []run.ExperimentSummary{}
	}
	return out, total, err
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
