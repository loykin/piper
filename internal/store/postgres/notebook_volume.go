package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/store/listsql"
)

type notebookVolumeRepo struct{ sqlxadapter.Source }

func NewNotebookVolumeRepo(exec *dbstore.Executor[*sqlx.DB], source string) notebook.VolumeRepository {
	return &notebookVolumeRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const pgVolumeCols = `project_id, id, label, work_dir, status, created_at, updated_at`

func (r *notebookVolumeRepo) Create(ctx context.Context, v *notebook.NotebookVolume) error {
	now := time.Now()
	v.CreatedAt = now
	v.UpdatedAt = now
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(
			`INSERT INTO notebook_volumes (project_id, id, label, work_dir, status, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q,
			v.ProjectID, v.ID, v.Label, v.WorkDir, v.Status, v.CreatedAt, v.UpdatedAt)
		return err
	})
}

func (r *notebookVolumeRepo) Get(ctx context.Context, projectID, id string) (*notebook.NotebookVolume, error) {
	var v notebook.NotebookVolume
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + pgVolumeCols + ` FROM notebook_volumes WHERE project_id=? AND id=?`)
		return db.GetContext(ctx, &v, q, projectID, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *notebookVolumeRepo) List(ctx context.Context, projectID string, f notebook.VolumeFilter) (listing.Page[*notebook.NotebookVolume], error) {
	return listsql.Read[*notebook.NotebookVolume](ctx, r, listsql.NotebookVolumes, pgVolumeCols, listsql.InProject(projectID).Equal("status", f.Status), f.Query)
}

func (r *notebookVolumeRepo) SetStatus(ctx context.Context, projectID, id, status string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE notebook_volumes SET status=?, updated_at=? WHERE project_id=? AND id=?`)
		_, err := db.ExecContext(ctx, q, status, time.Now(), projectID, id)
		return err
	})
}

func (r *notebookVolumeRepo) SetWorkDir(ctx context.Context, projectID, id, workDir string) error {
	return r.setColumn(ctx, projectID, id, "work_dir", workDir)
}

// setColumn writes one column of a volume row; col is a constant chosen by
// the caller, never input.
func (r *notebookVolumeRepo) setColumn(ctx context.Context, projectID, id, col string, v any) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		res, err := db.ExecContext(ctx, db.Rebind(`UPDATE notebook_volumes SET `+col+`=?, updated_at=? WHERE project_id=? AND id=?`), v, time.Now(), projectID, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: volume %q", notebook.ErrNotFound, id)
		}
		return nil
	})
}

func (r *notebookVolumeRepo) Delete(ctx context.Context, projectID, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM notebook_volumes WHERE project_id=? AND id=?`)
		_, err := db.ExecContext(ctx, q, projectID, id)
		return err
	})
}
