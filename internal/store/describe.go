package store

import (
	"context"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/settings"
)

// Describe tells where the database is and how large.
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
	label := "File"
	if r.driver == "postgres" {
		label = "Name"
	}
	return []settings.Item{settings.Text("Kind", place), settings.Text(label, name), settings.Bytes("Size", space.Bytes)}, settings.Health{State: settings.Healthy}
}
