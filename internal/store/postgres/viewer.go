package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/viewer"
)

type viewerRepo struct{ sqlxadapter.Source }

func NewViewerRepo(exec *dbstore.Executor[*sqlx.DB], source string) viewer.Repository {
	return &viewerRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *viewerRepo) Create(ctx context.Context, v *viewer.Viewer) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`
			INSERT INTO viewers
			  (id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q,
			v.ID, v.ProjectID, v.Type, v.RunID, v.StepName, v.Artifact,
			string(v.Status), v.Endpoint, v.PID, v.WorkDir,
			v.CreatedAt, v.UpdatedAt, v.ExpiresAt,
		)
		return err
	})
}

func (r *viewerRepo) Get(ctx context.Context, projectID, id string) (*viewer.Viewer, error) {
	var v viewer.Viewer
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`
			SELECT id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at
			FROM viewers WHERE project_id=? AND id=?`)
		return db.GetContext(ctx, &v, q, projectID, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

func (r *viewerRepo) List(ctx context.Context, projectID string) ([]*viewer.Viewer, error) {
	var vs []*viewer.Viewer
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`
			SELECT id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at
			FROM viewers WHERE project_id=? ORDER BY created_at DESC`)
		return db.SelectContext(ctx, &vs, q, projectID)
	})
	if vs == nil {
		vs = []*viewer.Viewer{}
	}
	return vs, err
}

func (r *viewerRepo) FindRunning(ctx context.Context, projectID, runID, stepName, artifact, typ string) (*viewer.Viewer, error) {
	var v viewer.Viewer
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`
			SELECT id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at
			FROM viewers
			WHERE project_id=? AND run_id=? AND step_name=? AND artifact=? AND type=? AND status='running'
			LIMIT 1`)
		return db.GetContext(ctx, &v, q, projectID, runID, stepName, artifact, typ)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

func (r *viewerRepo) UpdateStatus(ctx context.Context, projectID, id string, status viewer.Status, endpoint string, pid int, workDir string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE viewers SET status=?, endpoint=?, pid=?, work_dir=?, updated_at=? WHERE project_id=? AND id=?`)
		_, err := db.ExecContext(ctx, q, string(status), endpoint, pid, workDir, time.Now().UTC(), projectID, id)
		return err
	})
}

func (r *viewerRepo) ListExpired(ctx context.Context) ([]*viewer.Viewer, error) {
	var vs []*viewer.Viewer
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`
			SELECT id, project_id, type, run_id, step_name, artifact, status, endpoint, pid, work_dir, created_at, updated_at, expires_at
			FROM viewers WHERE expires_at IS NOT NULL AND expires_at < ?`)
		return db.SelectContext(ctx, &vs, q, time.Now().UTC())
	})
	return vs, err
}

func (r *viewerRepo) MarkStaleFailed(ctx context.Context) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE viewers SET status='failed', updated_at=? WHERE status IN ('starting','running')`)
		_, err := db.ExecContext(ctx, q, time.Now().UTC())
		return err
	})
}

func (r *viewerRepo) Delete(ctx context.Context, projectID, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM viewers WHERE project_id=? AND id=?`)
		_, err := db.ExecContext(ctx, q, projectID, id)
		return err
	})
}
