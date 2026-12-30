package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/store"
)

type runRequestRepo struct{ sqlxadapter.Source }

func NewRunRequestRepo(exec *dbstore.Executor[*sqlx.DB], source string) runrequest.Repository {
	return &runRequestRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const runRequestCols = `project_id, id, template_version_id, template_name, template_version, experiment, runs_json, status, error, run_ids_json, requested_by, client_id, idempotency_key, decided_by, decided_at, created_at, updated_at`

func (r *runRequestRepo) Create(ctx context.Context, q *runrequest.Request) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO run_requests (`+runRequestCols+`) VALUES (`+qmarks(17)+`)`),
			q.ProjectID, q.ID, q.TemplateVersionID, q.TemplateName, q.TemplateVersion, q.Experiment, q.RunsJSON, q.Status, q.Error, q.RunIDsJSON,
			q.RequestedBy, q.ClientID, q.IdempotencyKey, q.DecidedBy, q.DecidedAt, q.CreatedAt, q.UpdatedAt)
		if store.IsUniqueViolation(err) {
			return runrequest.ErrKeyReused
		}
		return err
	})
}

func (r *runRequestRepo) one(ctx context.Context, where string, args ...any) (*runrequest.Request, error) {
	var q runrequest.Request
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &q, db.Rebind(`SELECT `+runRequestCols+` FROM run_requests WHERE `+where), args...)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &q, nil
}

func (r *runRequestRepo) Get(ctx context.Context, projectID, id string) (*runrequest.Request, error) {
	return r.one(ctx, `project_id=? AND id=?`, projectID, id)
}

func (r *runRequestRepo) FindByKey(ctx context.Context, projectID, requestedBy, key string) (*runrequest.Request, error) {
	return r.one(ctx, `project_id=? AND requested_by=? AND idempotency_key=?`, projectID, requestedBy, key)
}

func (r *runRequestRepo) List(ctx context.Context, projectID string, limit, offset int) ([]*runrequest.Request, error) {
	query, args := `SELECT `+runRequestCols+` FROM run_requests WHERE project_id=? ORDER BY created_at DESC, id`, []any{projectID}
	if limit > 0 {
		query, args = query+` LIMIT ? OFFSET ?`, append(args, limit, offset)
	}
	var out []*runrequest.Request
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	return out, err
}

func (r *runRequestRepo) Count(ctx context.Context, projectID, status string) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &count, db.Rebind(`SELECT COUNT(*) FROM run_requests WHERE project_id=? AND (?='' OR status=?)`), projectID, status, status)
	})
	return count, err
}

func (r *runRequestRepo) ListStarting(ctx context.Context) ([]*runrequest.Request, error) {
	var out []*runrequest.Request
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(`SELECT `+runRequestCols+` FROM run_requests WHERE status=? ORDER BY created_at`), runrequest.StatusStarting)
	})
	return out, err
}

func (r *runRequestRepo) Move(ctx context.Context, from string, q *runrequest.Request) (bool, error) {
	var moved bool
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		res, err := db.ExecContext(ctx, db.Rebind(`UPDATE run_requests SET status=?, error=?, run_ids_json=?, decided_by=?, decided_at=?, updated_at=? WHERE project_id=? AND id=? AND status=?`),
			q.Status, q.Error, q.RunIDsJSON, q.DecidedBy, q.DecidedAt, q.UpdatedAt, q.ProjectID, q.ID, from)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		moved = n == 1
		return err
	})
	return moved, err
}
