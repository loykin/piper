package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/template"
)

type pipelineRepo struct{ sqlxadapter.Source }

func NewPipelineRepo(exec *dbstore.Executor[*sqlx.DB], source string) template.Repository {
	return &pipelineRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const selectCols = `project_id, id, name, version, description, tags, yaml, volume_id, created_by, client_id, created_at, updated_at`

func (r *pipelineRepo) NextVersion(ctx context.Context, projectID, name string) (int, error) {
	var maxVer int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT COALESCE(MAX(version), 0) FROM pipeline_templates WHERE project_id=? AND name=?`)
		return db.GetContext(ctx, &maxVer, q, projectID, name)
	})
	return maxVer + 1, err
}

// VersionExists reports whether (projectID, name, version) has a row.
func (r *pipelineRepo) VersionExists(ctx context.Context, projectID, name string, version int) (bool, error) {
	var n int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &n, db.Rebind(`SELECT COUNT(*) FROM pipeline_templates WHERE project_id=? AND name=? AND version=?`), projectID, name, version)
	})
	return n > 0, err
}

// Create inserts a new Template. t.Version must be set by the caller.
// Returns ErrVersionExists on (project_id, name, version) conflict.
func (r *pipelineRepo) Create(ctx context.Context, t *template.Template) error {
	if t.Tags == nil {
		t.Tags = []string{}
	}
	t.MarshalTagsJSON()

	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt = now

	if t.ID == "" {
		t.ID = uuid.NewString()
	}

	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`
			INSERT INTO pipeline_templates
			    (project_id, id, name, version, description, tags, yaml, volume_id, created_by, client_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q,
			t.ProjectID, t.ID, t.Name, t.Version,
			t.Description, t.TagsJSON, t.YAML, t.VolumeID, t.CreatedBy, t.ClientID,
			t.CreatedAt, t.UpdatedAt)
		if err != nil {
			if store.IsUniqueViolation(err) {
				return template.ErrVersionExists
			}
		}
		return err
	})
}

func (r *pipelineRepo) Get(ctx context.Context, projectID, id string) (*template.Template, error) {
	var t template.Template
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + selectCols + ` FROM pipeline_templates WHERE project_id=? AND id=?`)
		return db.GetContext(ctx, &t, q, projectID, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.AfterScan()
	return &t, nil
}

func (r *pipelineRepo) List(ctx context.Context, projectID string, f template.Filter) ([]*template.Template, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}

	var rows []*template.Template
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		if f.Name != "" {
			q := db.Rebind(`SELECT ` + selectCols + ` FROM pipeline_templates
				  WHERE project_id=? AND name=?
				  ORDER BY version DESC, created_at DESC LIMIT ? OFFSET ?`)
			return db.SelectContext(ctx, &rows, q, projectID, f.Name, limit, f.Offset)
		}
		q := db.Rebind(`SELECT ` + selectCols + ` FROM pipeline_templates
			  WHERE project_id=?
			  ORDER BY created_at DESC LIMIT ? OFFSET ?`)
		return db.SelectContext(ctx, &rows, q, projectID, limit, f.Offset)
	})
	if err != nil {
		return nil, err
	}
	for _, t := range rows {
		t.AfterScan()
	}
	return rows, nil
}

func (r *pipelineRepo) Count(ctx context.Context, projectID string, f template.Filter) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		if f.Name != "" {
			q := db.Rebind(`SELECT COUNT(*) FROM pipeline_templates WHERE project_id=? AND name=?`)
			return db.GetContext(ctx, &count, q, projectID, f.Name)
		}
		q := db.Rebind(`SELECT COUNT(*) FROM pipeline_templates WHERE project_id=?`)
		return db.GetContext(ctx, &count, q, projectID)
	})
	return count, err
}

func (r *pipelineRepo) Delete(ctx context.Context, projectID, id string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM pipeline_templates WHERE project_id=? AND id=?`)
		_, err := db.ExecContext(ctx, q, projectID, id)
		// 23503: a schedule's foreign key still references this version.
		if pgErr, ok := err.(*pq.Error); ok && pgErr.Code == "23503" {
			return template.ErrVersionInUse
		}
		return err
	})
}
