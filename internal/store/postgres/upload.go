package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/upload"
)

type uploadRepo struct{ sqlxadapter.Source }

func NewUploadRepo(exec *dbstore.Executor[*sqlx.DB], source string) upload.Repository {
	return &uploadRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const uploadCols = `project_id, id, name, file_count, size_bytes, created_by, created_at`

func (r *uploadRepo) Create(ctx context.Context, u *upload.Upload) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO uploads (`+uploadCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`),
			u.ProjectID, u.ID, u.Name, u.FileCount, u.SizeBytes, u.CreatedBy, u.CreatedAt)
		if store.IsUniqueViolation(err) {
			return upload.ErrNameTaken
		}
		return err
	})
}

func (r *uploadRepo) GetByName(ctx context.Context, projectID, name string) (*upload.Upload, error) {
	var u upload.Upload
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &u, db.Rebind(`SELECT `+uploadCols+` FROM uploads WHERE project_id=? AND name=?`), projectID, name)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *uploadRepo) List(ctx context.Context, projectID string, limit, offset int) ([]*upload.Upload, error) {
	out := []*upload.Upload{}
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := `SELECT ` + uploadCols + ` FROM uploads WHERE project_id=? ORDER BY name`
		args := []any{projectID}
		if limit > 0 {
			q += ` LIMIT ? OFFSET ?`
			args = append(args, limit, offset)
		}
		return db.SelectContext(ctx, &out, db.Rebind(q), args...)
	})
	return out, err
}

func (r *uploadRepo) Count(ctx context.Context, projectID string) (int, error) {
	var n int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &n, db.Rebind(`SELECT COUNT(*) FROM uploads WHERE project_id=?`), projectID)
	})
	return n, err
}

func (r *uploadRepo) Delete(ctx context.Context, projectID, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM uploads WHERE project_id=? AND id=?`), projectID, id)
		return err
	})
}
