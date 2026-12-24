package sqlite

import (
	"context"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/pipeline/run"
)

type stepRepo struct{ sqlxadapter.Source }

func NewStepRepo(exec *dbstore.Executor[*sqlx.DB], source string) run.StepRepository {
	return &stepRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *stepRepo) Upsert(ctx context.Context, s *run.Step) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.NamedExecContext(ctx, `
			INSERT INTO steps (project_id, run_id, step_name, status, started_at, ended_at, error, attempts)
			VALUES (:project_id, :run_id, :step_name, :status, :started_at, :ended_at, :error, :attempts)
			ON CONFLICT(project_id, run_id, step_name) DO UPDATE SET
				status=excluded.status, started_at=excluded.started_at,
				ended_at=excluded.ended_at, error=excluded.error, attempts=excluded.attempts
		`, s)
		return err
	})
}

func (r *stepRepo) UpsertCAS(ctx context.Context, s *run.Step) (bool, error) {
	var affected int64
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		res, err := db.NamedExecContext(ctx, `
			INSERT INTO steps (project_id, run_id, step_name, status, started_at, ended_at, error, attempts)
			VALUES (:project_id, :run_id, :step_name, :status, :started_at, :ended_at, :error, :attempts)
			ON CONFLICT(project_id, run_id, step_name) DO UPDATE SET
				status=excluded.status, started_at=excluded.started_at,
				ended_at=excluded.ended_at, error=excluded.error, attempts=excluded.attempts
			WHERE excluded.attempts >= steps.attempts
		`, s)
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

func (r *stepRepo) List(ctx context.Context, projectID, runID string) ([]*run.Step, error) {
	var steps []*run.Step
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &steps,
			`SELECT project_id, run_id, step_name, status, started_at, ended_at, error, attempts
			 FROM steps WHERE project_id=? AND run_id=?`, projectID, runID)
	})
	if steps == nil {
		steps = []*run.Step{}
	}
	return steps, err
}

func (r *stepRepo) DeleteByRun(ctx context.Context, projectID, runID string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, `DELETE FROM steps WHERE project_id=? AND run_id=?`, projectID, runID)
		return err
	})
}
