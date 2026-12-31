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

type notebookRepo struct{ sqlxadapter.Source }

func NewNotebookRepo(exec *dbstore.Executor[*sqlx.DB], source string) notebook.Repository {
	return &notebookRepo{Source: sqlxadapter.NewSource(source, exec)}
}

const notebookCols = `project_id, name, status, env, endpoint, work_dir, token, volume_id, reason, yaml, created_by, created_at, started_at, updated_at`

func (r *notebookRepo) Create(ctx context.Context, nb *notebook.NotebookServer) error {
	now := time.Now()
	nb.CreatedAt = now
	nb.StartedAt = now
	nb.UpdatedAt = now
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(
			`INSERT INTO notebook_servers (project_id, name, status, env, endpoint, work_dir, token, volume_id, reason, yaml, created_by, created_at, started_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		_, err := db.ExecContext(ctx, q,
			nb.ProjectID, nb.Name, nb.Status, nb.Env, nb.Endpoint, nb.WorkDir, nb.Token, nb.VolumeID, nb.Reason, nb.YAML,
			nb.CreatedBy, nb.CreatedAt, nb.StartedAt, nb.UpdatedAt)
		return err
	})
}

func (r *notebookRepo) Get(ctx context.Context, projectID, name string) (*notebook.NotebookServer, error) {
	var nb notebook.NotebookServer
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + notebookCols + ` FROM notebook_servers WHERE project_id=? AND name=?`)
		return db.GetContext(ctx, &nb, q, projectID, name)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &nb, nil
}

func (r *notebookRepo) SetRuntime(ctx context.Context, nb *notebook.NotebookServer) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE notebook_servers
			 SET endpoint=?, token=?, work_dir=?, env=?, updated_at=?
			 WHERE project_id=? AND name=?`)
		res, err := db.ExecContext(ctx, q,
			nb.Endpoint, nb.Token, nb.WorkDir, nb.Env, time.Now(), nb.ProjectID, nb.Name)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			if err == nil {
				err = fmt.Errorf("%w: notebook %q", notebook.ErrNotFound, nb.Name)
			}
			return err
		}
		return nil
	})
}

// ApplyStatusReport locks the row (FOR UPDATE) to read the status it
// replaces.
func (r *notebookRepo) ApplyStatusReport(ctx context.Context, projectID, name string, rep notebook.StatusReport) (previousStatus string, err error) {
	err = r.RunTx(ctx, func(ctx context.Context, tx *sqlx.Tx) error {
		if err := tx.GetContext(ctx, &previousStatus,
			tx.Rebind(`SELECT status FROM notebook_servers WHERE project_id=? AND name=? FOR UPDATE`), projectID, name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: notebook %q", notebook.ErrNotFound, name)
			}
			return err
		}
		_, err := tx.ExecContext(ctx,
			tx.Rebind(`UPDATE notebook_servers SET status=?, reason=?, updated_at=? WHERE project_id=? AND name=?`), rep.Status, rep.Reason, time.Now(), projectID, name)
		return err
	})
	return previousStatus, err
}

func (r *notebookRepo) SetStatus(ctx context.Context, projectID, name, status, reason string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE notebook_servers SET status=?, reason=?, updated_at=? WHERE project_id=? AND name=?`)
		_, err := db.ExecContext(ctx, q, status, reason, time.Now(), projectID, name)
		return err
	})
}

func (r *notebookRepo) List(ctx context.Context, projectID string, f notebook.ServerFilter) (listing.Page[*notebook.NotebookServer], error) {
	return listsql.Read[*notebook.NotebookServer](ctx, r, listsql.Notebooks, notebookCols, listsql.InProject(projectID).Equal("volume_id", f.VolumeID), f.Query)
}

func (r *notebookRepo) GetByVolumeID(ctx context.Context, projectID, volumeID string) (*notebook.NotebookServer, error) {
	var nb notebook.NotebookServer
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + notebookCols + ` FROM notebook_servers WHERE project_id=? AND volume_id=? ORDER BY updated_at DESC LIMIT 1`)
		return db.GetContext(ctx, &nb, q, projectID, volumeID)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &nb, nil
}

// Delete removes the notebook row. History is not written here: the
// notebook's last run was recorded when it ended (FinishRun).
func (r *notebookRepo) Delete(ctx context.Context, projectID, name string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM notebook_servers WHERE project_id=? AND name=?`)
		_, err := db.ExecContext(ctx, q, projectID, name)
		return err
	})
}

func (r *notebookRepo) StartRun(ctx context.Context, projectID, name string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		now := time.Now()
		q := db.Rebind(`UPDATE notebook_servers SET status=?, reason='', started_at=?, updated_at=? WHERE project_id=? AND name=?`)
		_, err := db.ExecContext(ctx, q, notebook.StatusStarting, now, now, projectID, name)
		return err
	})
}

// FinishRun ends the current run and records it in notebook_history in one
// transaction. The status guard makes the transition happen once: a second
// report of the same end (Delete's stop racing the driver's) updates no row
// and records nothing.
func (r *notebookRepo) FinishRun(ctx context.Context, projectID, name, status, reason string) (bool, error) {
	finished := false
	err := r.RunTx(ctx, func(ctx context.Context, tx *sqlx.Tx) error {
		now := time.Now()
		q := tx.Rebind(`UPDATE notebook_servers SET status=?, reason=?, updated_at=?
			WHERE project_id=? AND name=? AND status NOT IN (?, ?)`)
		res, err := tx.ExecContext(ctx, q, status, reason, now, projectID, name, notebook.StatusStopped, notebook.StatusFailed)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		var nb notebook.NotebookServer
		q = tx.Rebind(`SELECT ` + notebookCols + ` FROM notebook_servers WHERE project_id=? AND name=?`)
		if err := tx.GetContext(ctx, &nb, q, projectID, name); err != nil {
			return err
		}
		// One row per run: a run the runtime revived on its own (K8s
		// restarting a crashed container) and that ended again updates its
		// row to the latest end instead of adding another.
		q = tx.Rebind(`UPDATE notebook_history SET status=?, reason=?, stopped_at=?
			WHERE project_id=? AND name=? AND deployed_at=?`)
		res, err = tx.ExecContext(ctx, q, nb.Status, nb.Reason, now, projectID, name, nb.StartedAt)
		if err != nil {
			return fmt.Errorf("update history: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			q = tx.Rebind(
				`INSERT INTO notebook_history (project_id, name, status, env, work_dir, volume_id, reason, yaml, created_by, deployed_at, stopped_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
			if _, err := tx.ExecContext(ctx, q,
				nb.ProjectID, nb.Name, nb.Status, nb.Env, nb.WorkDir, nb.VolumeID, nb.Reason, nb.YAML, nb.CreatedBy, nb.StartedAt, now); err != nil {
				return fmt.Errorf("append history: %w", err)
			}
		}
		finished = true
		return nil
	})
	if err != nil {
		finished = false
	}
	return finished, err
}

func (r *notebookRepo) ListHistory(ctx context.Context, projectID string, q listing.Query) (listing.Page[*notebook.NotebookHistory], error) {
	const columns = `id, project_id, name, status, env, work_dir, volume_id, reason, yaml, created_by, deployed_at, stopped_at`
	return listsql.Read[*notebook.NotebookHistory](ctx, r, listsql.NotebookHistory, columns, listsql.InProject(projectID), q)
}

func (r *notebookRepo) PurgeHistoryBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	var affected int64
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`DELETE FROM notebook_history WHERE stopped_at < ?`)
		res, err := db.ExecContext(ctx, q, cutoff)
		if err != nil {
			return err
		}
		affected, err = res.RowsAffected()
		return err
	})
	return affected, err
}
