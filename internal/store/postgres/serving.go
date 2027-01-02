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
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store/listsql"
	"github.com/loykin/piper/internal/store/runsql"
)

type servingRepo struct{ sqlxadapter.Source }

func NewServingRepo(exec *dbstore.Executor[*sqlx.DB], source string) serving.Repository {
	return &servingRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const serviceCols = `project_id, name, id, number, run_id, artifact, status, reason, endpoint, namespace, yaml, created_by, created_at, updated_at`

func (r *servingRepo) Get(ctx context.Context, projectID, name string) (*serving.Service, error) {
	var svc serving.Service
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &svc, db.Rebind(`SELECT `+serviceCols+` FROM services WHERE project_id=? AND name=?`), projectID, name)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &svc, nil
}

func (r *servingRepo) List(ctx context.Context, projectID string, q listing.Query) (listing.Page[*serving.Service], error) {
	return listsql.Read[*serving.Service](ctx, r, listsql.Services, serviceCols, listsql.InProject(projectID), q)
}

func (r *servingRepo) Deployments(ctx context.Context, projectID, name string) ([]*serving.Service, error) {
	var deployments []*serving.Service
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &deployments, db.Rebind(`SELECT `+serviceCols+` FROM service_deployments WHERE project_id=? AND name=? ORDER BY number DESC`), projectID, name)
	})
	return deployments, err
}

func (r *servingRepo) Add(ctx context.Context, svc *serving.Service) ([]*serving.Service, error) {
	now := time.Now()
	svc.CreatedAt, svc.UpdatedAt = now, now
	var older []*serving.Service
	err := r.RunTx(ctx, func(ctx context.Context, tx *sqlx.Tx) error {
		if err := runsql.Use(ctx, tx, svc.ProjectID, svc.RunID); err != nil {
			return err
		}
		if err := archiveDeployments(ctx, tx, `project_id=? AND name=? AND status='stopped'`, svc.ProjectID, svc.Name); err != nil {
			return err
		}
		if err := tx.SelectContext(ctx, &older, tx.Rebind(`SELECT `+serviceCols+` FROM service_deployments WHERE project_id=? AND name=? ORDER BY number DESC`), svc.ProjectID, svc.Name); err != nil {
			return err
		}
		svc.Number = 1
		if len(older) > 0 {
			svc.Number = older[0].Number + 1
		}
		_, err := tx.NamedExecContext(ctx, `INSERT INTO service_deployments (`+serviceCols+`)
			VALUES (:project_id, :name, :id, :number, :run_id, :artifact, :status, :reason, :endpoint, :namespace, :yaml, :created_by, :created_at, :updated_at)`, svc)
		return err
	})
	return older, err
}

func (r *servingRepo) SetStatus(ctx context.Context, svc *serving.Service, status, reason string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`UPDATE service_deployments SET status=?, reason=?, updated_at=? WHERE project_id=? AND name=? AND id=?`), status, reason, time.Now(), svc.ProjectID, svc.Name, svc.ID)
		return err
	})
}

func (r *servingRepo) End(ctx context.Context, svc *serving.Service, reason string) error {
	return r.RunTx(ctx, func(ctx context.Context, tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE service_deployments SET status='stopped', reason=?, updated_at=?
			WHERE project_id=? AND name=? AND id=? AND status NOT IN ('stopped', 'failed')`), reason, time.Now(), svc.ProjectID, svc.Name, svc.ID); err != nil {
			return err
		}
		return archiveDeployments(ctx, tx, `project_id=? AND name=? AND id=?
			AND number < (SELECT MAX(number) FROM service_deployments WHERE project_id=? AND name=?)`,
			svc.ProjectID, svc.Name, svc.ID, svc.ProjectID, svc.Name)
	})
}

func (r *servingRepo) SetRuntime(ctx context.Context, svc *serving.Service) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`UPDATE service_deployments SET endpoint=?, namespace=?, updated_at=? WHERE project_id=? AND name=? AND id=?`), svc.Endpoint, svc.Namespace, time.Now(), svc.ProjectID, svc.Name, svc.ID)
		return err
	})
}

func (r *servingRepo) Delete(ctx context.Context, projectID, name string) error {
	return r.RunTx(ctx, func(ctx context.Context, tx *sqlx.Tx) error {
		return archiveDeployments(ctx, tx, `project_id=? AND name=?`, projectID, name)
	})
}

// archiveDeployments moves the deployments that match where, all ended, to service_history.
func archiveDeployments(ctx context.Context, tx *sqlx.Tx, where string, args ...any) error {
	var ended []*serving.Service
	if err := tx.SelectContext(ctx, &ended, tx.Rebind(`SELECT `+serviceCols+` FROM service_deployments WHERE `+where+` ORDER BY number`), args...); err != nil {
		return err
	}
	for _, svc := range ended {
		if _, err := tx.NamedExecContext(ctx, `INSERT INTO service_history (project_id, name, run_id, artifact, status, reason, endpoint, namespace, yaml, created_by, deployed_at, stopped_at)
			VALUES (:project_id, :name, :run_id, :artifact, :status, :reason, :endpoint, :namespace, :yaml, :created_by, :created_at, :updated_at)`, svc); err != nil {
			return fmt.Errorf("append history: %w", err)
		}
		if _, err := tx.NamedExecContext(ctx, `DELETE FROM service_deployments WHERE project_id=:project_id AND name=:name AND id=:id`, svc); err != nil {
			return err
		}
	}
	return nil
}

func (r *servingRepo) ListHistory(ctx context.Context, projectID string, q listing.Query) (listing.Page[*serving.ServiceHistory], error) {
	const columns = `id, project_id, name, run_id, artifact, status, reason, endpoint, namespace, yaml, created_by, deployed_at, stopped_at`
	return listsql.Read[*serving.ServiceHistory](ctx, r, listsql.ServiceHistory, columns, listsql.InProject(projectID), q)
}
