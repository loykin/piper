package execstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/rundelete"
	"github.com/loykin/piper/internal/store"
)

var _ rundelete.Settings = (*Repos)(nil)

// RetentionOf reads the project's row of project_retention.
func (r *Repos) RetentionOf(ctx context.Context, projectID string) (rundelete.Setting, error) {
	var row struct {
		FilesDays *int `db:"files_days"`
		RunDays   *int `db:"run_days"`
	}
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &row, db.Rebind(`SELECT files_days, run_days FROM project_retention WHERE project_id=?`), projectID)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return rundelete.Setting{}, nil
	}
	return rundelete.Setting(row), err
}

func (r *Repos) SetRetention(ctx context.Context, projectID string, s rundelete.Setting) error {
	return r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO project_retention (project_id, files_days, run_days) VALUES (?, ?, ?)
			ON CONFLICT(project_id) DO UPDATE SET files_days=EXCLUDED.files_days, run_days=EXCLUDED.run_days`), projectID, s.FilesDays, s.RunDays)
		return err
	})
}
