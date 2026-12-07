package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"
	"github.com/loykin/piper/internal/project"
)

type directoryRepo struct{ sqlxadapter.Source }

// NewDirectoryRepo is the control plane's project directory.
func NewDirectoryRepo(exec *dbstore.Executor[*sqlx.DB], source string) project.Repository {
	return &directoryRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func (r *directoryRepo) Create(ctx context.Context, p *project.Project) error {
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.OwnerMemberID == "" {
		p.OwnerMemberID = project.LocalMemberID
	}
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.NamedExecContext(ctx,
			`INSERT INTO project_directory (id, name, description, owner_member_id, created_at, updated_at)
			 VALUES (:id, :name, :description, :owner_member_id, :created_at, :updated_at)`,
			p)
		return err
	})
}

func (r *directoryRepo) Get(ctx context.Context, id string) (*project.Project, error) {
	var p project.Project
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT id, name, description, owner_member_id, created_at, updated_at FROM project_directory WHERE id=?`)
		return db.GetContext(ctx, &p, q, id)
	})
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *directoryRepo) List(ctx context.Context) ([]*project.Project, error) {
	var projects []*project.Project
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &projects,
			`SELECT id, name, description, owner_member_id, created_at, updated_at FROM project_directory ORDER BY created_at ASC`)
	})
	if projects == nil {
		projects = []*project.Project{}
	}
	return projects, err
}

func (r *directoryRepo) Delete(ctx context.Context, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM project_directory WHERE id=?`)
		_, err := db.ExecContext(ctx, q, id)
		return err
	})
}
