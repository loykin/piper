package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"
	sqlxadapter "github.com/loykin/dbstore/adapters/sqlx"

	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/store"
)

type executionRepo struct{ sqlxadapter.Source }

// NewNotebookExecutionRepo constructs the PostgreSQL implementation of
// execution.Repository. Same pattern as NewNotebookRepo in notebook.go:
// every query is written with "?" bindvars and rebound via db.Rebind before
// use, matching this package's existing convention.
func NewNotebookExecutionRepo(exec *dbstore.Executor[*sqlx.DB], source string) execution.Repository {
	return &executionRepo{Source: sqlxadapter.NewSource(source, exec)}
}

func qmarks(n int) string {
	if n <= 0 {
		return ""
	}
	s := strings.Repeat("?, ", n)
	return s[:len(s)-2]
}

const executionCols = `id, project_id, notebook_name, notebook_path, result_path, kind, edit_mode, cell_index, status, requested_by, client_id, idempotency_key, request_hash, source_sha256, base_content_hash, current_cell, total_cells, error_code, error_message, approved_by, approved_at, denied_by, denied_at, queued_at, started_at, finished_at, updated_at`

func (r *executionRepo) CreateExecution(ctx context.Context, e *execution.NotebookExecution) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`INSERT INTO notebook_executions (` + executionCols + `) VALUES (` + qmarks(27) + `)`)
		_, err := db.ExecContext(ctx, q,
			e.ID, e.ProjectID, e.NotebookName, e.NotebookPath, e.ResultPath, e.Kind, e.EditMode, e.CellIndex, e.Status,
			e.RequestedBy, e.ClientID, e.IdempotencyKey, e.RequestHash, e.SourceSHA256, e.BaseContentHash,
			e.CurrentCell, e.TotalCells, e.ErrorCode, e.ErrorMessage,
			e.ApprovedBy, e.ApprovedAt, e.DeniedBy, e.DeniedAt, e.QueuedAt, e.StartedAt, e.FinishedAt, e.UpdatedAt)
		if err != nil {
			if store.IsUniqueViolation(err) {
				return execution.ErrConflict
			}
			return err
		}
		return nil
	})
}

func (r *executionRepo) GetExecution(ctx context.Context, projectID, id string) (*execution.NotebookExecution, error) {
	var e execution.NotebookExecution
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + executionCols + ` FROM notebook_executions WHERE project_id=? AND id=?`)
		return db.GetContext(ctx, &e, q, projectID, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *executionRepo) FindExecutionByIdempotencyKey(ctx context.Context, projectID, notebookName, requestedBy, idempotencyKey string) (*execution.NotebookExecution, error) {
	if idempotencyKey == "" {
		return nil, nil
	}
	var e execution.NotebookExecution
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT ` + executionCols + ` FROM notebook_executions WHERE project_id=? AND notebook_name=? AND requested_by=? AND idempotency_key=?`)
		return db.GetContext(ctx, &e, q, projectID, notebookName, requestedBy, idempotencyKey)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *executionRepo) ListExecutions(ctx context.Context, projectID, notebookName string, limit, offset int) ([]*execution.NotebookExecution, error) {
	query := `SELECT ` + executionCols + ` FROM notebook_executions WHERE project_id=?`
	args := []any{projectID}
	if notebookName != "" {
		query += ` AND notebook_name=?`
		args = append(args, notebookName)
	}
	query += ` ORDER BY queued_at DESC`
	if limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	var out []*execution.NotebookExecution
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	if out == nil {
		out = []*execution.NotebookExecution{}
	}
	return out, err
}

func (r *executionRepo) CountExecutions(ctx context.Context, projectID, notebookName string) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		if notebookName == "" {
			return db.GetContext(ctx, &count, db.Rebind(`SELECT COUNT(*) FROM notebook_executions WHERE project_id=?`), projectID)
		}
		q := db.Rebind(`SELECT COUNT(*) FROM notebook_executions WHERE project_id=? AND notebook_name=?`)
		return db.GetContext(ctx, &count, q, projectID, notebookName)
	})
	return count, err
}

func (r *executionRepo) UpdateExecution(ctx context.Context, e *execution.NotebookExecution) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`UPDATE notebook_executions SET status=?, current_cell=?, total_cells=?, error_code=?, error_message=?, approved_by=?, approved_at=?, denied_by=?, denied_at=?, started_at=?, finished_at=?, updated_at=? WHERE project_id=? AND id=?`)
		res, err := db.ExecContext(ctx, q,
			e.Status, e.CurrentCell, e.TotalCells, e.ErrorCode, e.ErrorMessage,
			e.ApprovedBy, e.ApprovedAt, e.DeniedBy, e.DeniedAt, e.StartedAt, e.FinishedAt, e.UpdatedAt, e.ProjectID, e.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return execution.ErrNotFound
		}
		return nil
	})
}

func (r *executionRepo) CountRunningExecutions(ctx context.Context, projectID, notebookName string) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT COUNT(*) FROM notebook_executions WHERE project_id=? AND notebook_name=? AND status=?`)
		return db.GetContext(ctx, &count, q, projectID, notebookName, execution.StatusRunning)
	})
	return count, err
}

func (r *executionRepo) CountQueuedExecutions(ctx context.Context, projectID string) (int, error) {
	var count int
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		q := db.Rebind(`SELECT COUNT(*) FROM notebook_executions WHERE project_id=? AND status IN (?, ?)`)
		return db.GetContext(ctx, &count, q, projectID, execution.StatusQueued, execution.StatusAwaitingApproval)
	})
	return count, err
}

func (r *executionRepo) ListExecutionsByStatus(ctx context.Context, statuses []string) ([]*execution.NotebookExecution, error) {
	if len(statuses) == 0 {
		return []*execution.NotebookExecution{}, nil
	}
	var out []*execution.NotebookExecution
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		query, args, err := sqlx.In(`SELECT `+executionCols+` FROM notebook_executions WHERE status IN (?) ORDER BY queued_at`, statuses)
		if err != nil {
			return err
		}
		return db.SelectContext(ctx, &out, db.Rebind(query), args...)
	})
	if out == nil {
		out = []*execution.NotebookExecution{}
	}
	return out, err
}

func (r *executionRepo) GetExecutionPolicy(ctx context.Context, projectID string) (execution.ExecutionPolicy, error) {
	policy := execution.ExecutionPolicy{ArtifactContents: true}
	err := r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		return db.QueryRowxContext(ctx, db.Rebind(`SELECT mcp_policy, artifact_contents FROM notebook_execution_policy WHERE project_id=?`), projectID).Scan(&policy.MCPPolicy, &policy.ArtifactContents)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return policy, nil
	}
	return policy, err
}

// An empty mcp_policy in the row means the installation's default.
func (r *executionRepo) SetExecutionPolicy(ctx context.Context, projectID string, change execution.ExecutionPolicyChange, updatedBy string) error {
	return r.Run(ctx, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO notebook_execution_policy AS p (project_id, mcp_policy, artifact_contents, updated_by, updated_at) VALUES (?, ?, COALESCE(CAST(? AS BOOLEAN), TRUE), ?, ?)
			 ON CONFLICT (project_id) DO UPDATE SET mcp_policy=CASE WHEN excluded.mcp_policy='' THEN p.mcp_policy ELSE excluded.mcp_policy END,
			   artifact_contents=COALESCE(CAST(? AS BOOLEAN), p.artifact_contents), updated_by=excluded.updated_by, updated_at=excluded.updated_at`),
			projectID, change.MCPPolicy, change.ArtifactContents, updatedBy, time.Now(), change.ArtifactContents)
		return err
	})
}
