package store

import (
	"context"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/settings"
)

// Describe tells where the database is, how large, and what becomes of the
// space of deleted rows.
func (r Conn) Describe(ctx context.Context) ([]settings.Item, settings.Health) {
	place, name := "SQLite", ""
	query := `SELECT file FROM pragma_database_list WHERE name='main'`
	if r.driver == "postgres" {
		place, query = "PostgreSQL", `SELECT current_database() || coalesce(' on ' || host(inet_server_addr()), '')`
	}
	space, err := r.Space(ctx)
	if err == nil {
		err = r.executor.Run(ctx, PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
			return db.GetContext(ctx, &name, query)
		})
	}
	if err != nil {
		return []settings.Item{settings.Text("Kind", place)}, settings.Health{State: settings.Unreachable, Message: redact.String(err.Error())}
	}
	items := []settings.Item{settings.Text("Kind", place)}
	if r.driver == "postgres" {
		return append(items, settings.Text("Name", name), settings.Bytes("Size", space.Bytes),
			settings.Text("Space of Deleted Rows", "Used again by PostgreSQL (autovacuum)")), settings.Health{State: settings.Healthy}
	}
	freed := "Returned to the disk after each pass"
	if space.Kept != nil {
		freed = "Only used again, the file does not shrink: " + redact.String(space.Kept.Error())
	}
	return append(items, settings.Text("File", name), settings.Bytes("Size", space.Bytes),
		settings.Bytes("Free Inside the File", space.Free), settings.Text("Space of Deleted Rows", freed)), settings.Health{State: settings.Healthy}
}
