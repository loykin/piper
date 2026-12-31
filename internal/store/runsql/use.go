// Package runsql is the part of runs that the repositories of other domains
// need in their own transactions, the same for both databases.
package runsql

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/pipeline/run"
)

// Use is called in the transaction that writes a row that needs the files of
// a run ("" is none). It answers run.ErrDeleted when they are deleted or about
// to be, and locks the run's row: a deletion marks the run before, and is seen
// here, or after, and sees the new row (execstore.Repos.MarkDue).
func Use(ctx context.Context, tx *sqlx.Tx, projectID, runID string) error {
	if runID == "" {
		return nil
	}
	query := `SELECT deletion FROM runs WHERE project_id=? AND id=?`
	if tx.DriverName() == "postgres" {
		query += ` FOR SHARE`
	}
	var deletion string
	err := tx.GetContext(ctx, &deletion, tx.Rebind(query), projectID, runID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && deletion != "" {
		return run.ErrDeleted
	}
	return err
}
