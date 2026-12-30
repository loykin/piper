package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/experimentchart"
)

type experimentChartRepo struct{ sqlxadapter.Source }

func NewExperimentChartRepo(exec *dbstore.Executor[*sqlx.DB], source string) experimentchart.Repository {
	return &experimentChartRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *experimentChartRepo) Get(ctx context.Context, projectID, experiment string) (*experimentchart.Board, error) {
	var b experimentchart.Board
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &b, db.Rebind(`SELECT project_id, experiment, charts_json, revision, updated_by, updated_at
			FROM experiment_charts WHERE project_id=? AND experiment=?`), projectID, experiment)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// exec runs a statement and says whether it changed a row.
func (r *experimentChartRepo) exec(ctx context.Context, query string, args ...any) (bool, error) {
	var changed bool
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		res, err := db.ExecContext(ctx, db.Rebind(query), args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		changed = n == 1
		return err
	})
	return changed, err
}

func (r *experimentChartRepo) Save(ctx context.Context, from string, b *experimentchart.Board) (bool, error) {
	query, args := `INSERT INTO experiment_charts (charts_json, revision, updated_by, updated_at, project_id, experiment)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (project_id, experiment) DO NOTHING`,
		[]any{b.ChartsJSON, b.Revision, b.UpdatedBy, b.UpdatedAt, b.ProjectID, b.Experiment}
	if from != "" {
		query = `UPDATE experiment_charts SET charts_json=?, revision=?, updated_by=?, updated_at=?
			WHERE project_id=? AND experiment=? AND revision=?`
		args = append(args, from)
	}
	return r.exec(ctx, query, args...)
}

func (r *experimentChartRepo) Delete(ctx context.Context, projectID, experiment string) (bool, error) {
	return r.exec(ctx, `DELETE FROM experiment_charts WHERE project_id=? AND experiment=?`, projectID, experiment)
}
