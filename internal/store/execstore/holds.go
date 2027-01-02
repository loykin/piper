package execstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/store"
)

// runTables says what each table that names a run is to it. A new table with
// such a column must be added here, or TestEveryTableOfARunIsKnown fails.
var runTables = map[string]runTable{
	"service_deployments":       {column: "run_id", use: holdsRun},
	"tensorboards":              {column: "run_id", use: holdsRun},
	"steps":                     {column: "run_id", use: partOfRun},
	"run_metrics":               {column: "run_id", use: partOfRun},
	"mlflow_run_links":          {column: "source_id", use: partOfRun},
	"integration_outbox_events": {column: "aggregate_id", use: partOfRun},
	"service_history":           {column: "run_id", use: history},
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
	// partOfRun: deleted with the row of the run.
	partOfRun
	// history tells what happened, and stays when the run is gone.
	history
)

// ServiceWithModel is the name of a service of the project deployed from the
// model (service_deployments.artifact), or "" when none is.
func (r *Repos) ServiceWithModel(ctx context.Context, projectID, model string) (string, error) {
	var name string
	err := r.Executor().Run(ctx, store.PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		return db.GetContext(ctx, &name, db.Rebind("SELECT name FROM service_deployments WHERE project_id=? AND artifact=? ORDER BY name LIMIT 1"), projectID, model)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}
