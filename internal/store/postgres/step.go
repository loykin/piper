package postgres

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
				status=EXCLUDED.status, started_at=EXCLUDED.started_at,
				ended_at=EXCLUDED.ended_at, error=EXCLUDED.error, attempts=EXCLUDED.attempts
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
				status=EXCLUDED.status, started_at=EXCLUDED.started_at,
				ended_at=EXCLUDED.ended_at, error=EXCLUDED.error, attempts=EXCLUDED.attempts
			WHERE EXCLUDED.attempts >= steps.attempts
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
		q := db.Rebind(`SELECT project_id, run_id, step_name, status, started_at, ended_at, error, attempts
			FROM steps WHERE project_id=? AND run_id=?`)
		return db.SelectContext(ctx, &steps, q, projectID, runID)
	})
	if steps == nil {
		steps = []*run.Step{}
	}
	return steps, err
}

func (r *stepRepo) ListByRuns(ctx context.Context, projectID string, runIDs []string) (map[string][]*run.Step, error) {
	out := make(map[string][]*run.Step, len(runIDs))
	if len(runIDs) == 0 {
		return out, nil
	}
	var steps []*run.Step
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		query, args, err := sqlx.In(
			`SELECT project_id, run_id, step_name, status, started_at, ended_at, error, attempts
			 FROM steps WHERE project_id=? AND run_id IN (?)`,
			projectID, runIDs,
		)
		if err != nil {
			return err
		}
		query = db.Rebind(query)
		return db.SelectContext(ctx, &steps, query, args...)
	})
	if err != nil {
		return nil, err
	}
	for _, step := range steps {
		out[step.RunID] = append(out[step.RunID], step)
	}
	return out, nil
}

func (r *stepRepo) DeleteByRun(ctx context.Context, projectID, runID string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM steps WHERE project_id=? AND run_id=?`)
		_, err := db.ExecContext(ctx, q, projectID, runID)
		return err
	})
}
