package execstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/store"
)

// runTables says what each table that names a run is to it. A new table with
// such a column must be added here, or TestEveryTableOfARunIsKnown fails.
var runTables = map[string]runTable{
	"services":         {column: "run_id", use: holdsRun},
	"tensorboards":     {column: "run_id", use: holdsRun},
	"steps":            {column: "run_id", use: partOfRun},
	"run_metrics":      {column: "run_id", use: partOfRun},
	"mlflow_run_links": {column: "source_id", use: partOfRun},
	"service_history":  {column: "run_id", use: history},
}

type runTable struct {
	column string
	use    runUse
}

type runUse int

const (
	// holdsRun: the run and its files stay while the row is there, whatever its
	// status. A running server reads the files, a stopped one starts from them.
	holdsRun runUse = iota + 1
	// partOfRun: nothing without the run.
	partOfRun
	// history tells what happened, and stays when the run is gone.
	history
)

// HeldRuns are the runs of the project that a service or a TensorBoard has.
func (r *Repos) HeldRuns(ctx context.Context, projectID string) (map[string]bool, error) {
	var parts []string
	var args []any
	for table, t := range runTables {
		if t.use == holdsRun {
			parts = append(parts, "SELECT "+t.column+" FROM "+table+" WHERE project_id=? AND "+t.column+"<>''")
			args = append(args, projectID)
		}
	}
	var ids []string
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.SelectContext(ctx, &ids, db.Rebind(strings.Join(parts, " UNION ")), args...)
	})
	held := make(map[string]bool, len(ids))
	for _, id := range ids {
		held[id] = true
	}
	return held, err
}

// ServiceWithModel is the name of a service of the project deployed from the
// model (services.artifact), or "" when none is.
func (r *Repos) ServiceWithModel(ctx context.Context, projectID, model string) (string, error) {
	var name string
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &name, db.Rebind("SELECT name FROM services WHERE project_id=? AND artifact=? ORDER BY name LIMIT 1"), projectID, model)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}
