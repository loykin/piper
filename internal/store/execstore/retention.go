package execstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/rundelete"
	"github.com/loykin/piper/internal/store"
)

var _ rundelete.Settings = (*Repos)(nil)

// RetentionOf reads the project's row of project_retention.
func (r *Repos) RetentionOf(ctx context.Context, projectID string) (rundelete.Setting, *rundelete.Deleted, error) {
	var row struct {
		FilesDays *int       `db:"files_days"`
		RunDays   *int       `db:"run_days"`
		UpdatedBy string     `db:"updated_by"`
		UpdatedAt *time.Time `db:"updated_at"`
		At        *time.Time `db:"deleted_at"`
		Files     int64      `db:"deleted_files"`
		Runs      int64      `db:"deleted_runs"`
		Failed    bool       `db:"failed"`
	}
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &row, db.Rebind(`SELECT files_days, run_days, updated_by, updated_at, deleted_at, deleted_files, deleted_runs, failed FROM project_retention WHERE project_id=?`), projectID)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return rundelete.Setting{}, nil, nil
	}
	setting := rundelete.Setting{FilesDays: row.FilesDays, RunDays: row.RunDays, UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt}
	if err != nil || row.At == nil {
		return setting, nil, err
	}
	return setting, &rundelete.Deleted{At: *row.At, Files: row.Files, Runs: row.Runs, Failed: row.Failed}, nil
}

func (r *Repos) SetRetention(ctx context.Context, projectID string, s rundelete.Setting) error {
	return r.putRetention(ctx, `INSERT INTO project_retention (project_id, files_days, run_days, updated_by, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(project_id) DO UPDATE SET files_days=EXCLUDED.files_days, run_days=EXCLUDED.run_days, updated_by=EXCLUDED.updated_by, updated_at=EXCLUDED.updated_at`,
		projectID, s.FilesDays, s.RunDays, s.UpdatedBy, s.UpdatedAt)
}

func (r *Repos) SetDeleted(ctx context.Context, projectID string, d rundelete.Deleted) error {
	return r.putRetention(ctx, `INSERT INTO project_retention (project_id, deleted_at, deleted_files, deleted_runs, failed) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(project_id) DO UPDATE SET deleted_at=EXCLUDED.deleted_at, deleted_files=EXCLUDED.deleted_files, deleted_runs=EXCLUDED.deleted_runs, failed=EXCLUDED.failed`,
		projectID, d.At.UTC(), d.Files, d.Runs, d.Failed)
}

func (r *Repos) putRetention(ctx context.Context, query string, args ...any) error {
	return r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(query), args...)
		return err
	})
}

func (r *Repos) OwnRetention(ctx context.Context) (int64, error) {
	var n int64
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &n, `SELECT COUNT(*) FROM project_retention WHERE files_days IS NOT NULL OR run_days IS NOT NULL`)
	})
	return n, err
}
