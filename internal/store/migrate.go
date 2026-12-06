package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
)

// Each plane has its own migration set and its own goose version table, so
// the two sets migrate independently, also when both planes' DSNs name one
// Postgres database (docs/design/control-execution-split.md §2).

//go:embed migrations/control/sqlite/*.sql migrations/control/postgres/*.sql
var controlMigrationsFS embed.FS

//go:embed migrations/execution/sqlite/*.sql migrations/execution/postgres/*.sql
var executionMigrationsFS embed.FS

// Plane names a migration set.
type Plane string

const (
	PlaneControl   Plane = "control"
	PlaneExecution Plane = "execution"
)

// versionTable is the goose version table of each plane's migration set.
func (p Plane) versionTable() string { return "goose_" + string(p) + "_version" }

func (p Plane) migrations() embed.FS {
	if p == PlaneControl {
		return controlMigrationsFS
	}
	return executionMigrationsFS
}

// Migrate runs the plane's pending migrations against db. Exported so admin
// CLI commands (e.g. piper user) can bootstrap a fresh control database
// before operating on it.
func Migrate(ctx context.Context, db *sqlx.DB, driver string, plane Plane) error {
	var dialect goose.Dialect
	var dir string
	switch normalizeDriver(driver) {
	case "sqlite":
		dialect, dir = goose.DialectSQLite3, "sqlite"
	case "postgres":
		dialect, dir = goose.DialectPostgres, "postgres"
	default:
		return fmt.Errorf("unsupported db driver: %s", driver)
	}
	sub, err := fs.Sub(plane.migrations(), "migrations/"+string(plane)+"/"+dir)
	if err != nil {
		return fmt.Errorf("%s migrations: %w", plane, err)
	}
	provider, err := goose.NewProvider(dialect, db.DB, sub,
		goose.WithTableName(plane.versionTable()),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return fmt.Errorf("%s migrations: %w", plane, err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("%s migrations: goose up: %w", plane, err)
	}
	return nil
}
