package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/listsql"
	"github.com/loykin/piper/internal/store/runsql"
	"github.com/loykin/piper/internal/tensorboard"
)

type tensorboardRepo struct{ sqlxadapter.Source }

func NewTensorBoardRepo(exec *dbstore.Executor[*sqlx.DB], source string) tensorboard.Repository {
	return &tensorboardRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const tensorboardCols = `project_id, name, run_id, artifact, status, reason, endpoint, namespace, yaml, created_by, created_at, updated_at`

func (r *tensorboardRepo) exec(ctx context.Context, query string, args ...any) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(query), args...)
		return err
	})
}

func (r *tensorboardRepo) Create(ctx context.Context, tb *tensorboard.TensorBoard) error {
	tb.CreatedAt = time.Now()
	tb.UpdatedAt = tb.CreatedAt
	err := r.RunTx(ctx, func(ctx context.Context, tx *sqlx.Tx) error {
		if err := runsql.Use(ctx, tx, tb.ProjectID, tb.RunID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, tx.Rebind(`INSERT INTO tensorboards (`+tensorboardCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			tb.ProjectID, tb.Name, tb.RunID, tb.Artifact, tb.Status, tb.Reason, tb.Endpoint, tb.Namespace, tb.YAML, tb.CreatedBy, tb.CreatedAt, tb.UpdatedAt)
		return err
	})
	if store.IsUniqueViolation(err) {
		return tensorboard.ErrExists
	}
	return err
}

func (r *tensorboardRepo) Get(ctx context.Context, projectID, name string) (*tensorboard.TensorBoard, error) {
	var tb tensorboard.TensorBoard
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &tb, db.Rebind(`SELECT `+tensorboardCols+` FROM tensorboards WHERE project_id=? AND name=?`), projectID, name)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &tb, nil
}

func (r *tensorboardRepo) List(ctx context.Context, projectID string, q listing.Query) (listing.Page[*tensorboard.TensorBoard], error) {
	return listsql.Read[*tensorboard.TensorBoard](ctx, r, listsql.TensorBoards, tensorboardCols, listsql.InProject(projectID), q)
}

func (r *tensorboardRepo) SetStatus(ctx context.Context, projectID, name, status, reason, endpoint string) error {
	return r.exec(ctx, `UPDATE tensorboards
		SET status=?, reason=?, endpoint=CASE WHEN ? <> '' THEN ? ELSE endpoint END, updated_at=?
		WHERE project_id=? AND name=?`, status, reason, endpoint, endpoint, time.Now(), projectID, name)
}

func (r *tensorboardRepo) SetPlacement(ctx context.Context, projectID, name string, placed folderserver.Placement) error {
	return r.exec(ctx, `UPDATE tensorboards SET endpoint=?, namespace=?, updated_at=? WHERE project_id=? AND name=?`,
		placed.Endpoint, placed.Namespace, time.Now(), projectID, name)
}

func (r *tensorboardRepo) Delete(ctx context.Context, projectID, name string) error {
	return r.exec(ctx, `DELETE FROM tensorboards WHERE project_id=? AND name=?`, projectID, name)
}
