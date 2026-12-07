package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/project"
)

type projectRepo struct{ sqlxadapter.Source }

// NewProjectRepo is the execution plane's own projects table.
func NewProjectRepo(exec *dbstore.Executor[*sqlx.DB], source string) project.ExecutionRepository {
	return &projectRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *projectRepo) Create(ctx context.Context, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, `INSERT INTO projects (id, created_at) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, id, time.Now().UTC())
		return err
	})
}

func (r *projectRepo) Get(ctx context.Context, id string) (*project.ExecutionProject, error) {
	var p project.ExecutionProject
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &p, `SELECT id, created_at FROM projects WHERE id=$1`, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *projectRepo) List(ctx context.Context) ([]*project.ExecutionProject, error) {
	projects := []*project.ExecutionProject{}
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &projects, `SELECT id, created_at FROM projects ORDER BY created_at ASC, id ASC`)
	})
	return projects, err
}

func (r *projectRepo) Delete(ctx context.Context, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, `DELETE FROM projects WHERE id=$1`, id)
		return err
	})
}
