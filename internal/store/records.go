package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/loykin/piper/internal/retention"
)

// Records is a table whose rows tell what happened: nothing reads them to go on,
// so they are deleted some time after At.
type Records struct {
	Table string
	// At is when a row's story ended, as an SQL expression.
	At string
	// Where leaves out the rows still in use; "" for none.
	Where string
}

// recordsBatch is how many rows one statement deletes: with one connection to a
// SQLite file everything else waits for it.
const recordsBatch = 1000

// RecordJobs is one job for each table, which deletes what is older than ttl.
func (r Conn) RecordJobs(ttl time.Duration, tables []Records) []retention.Job {
	row := "rowid"
	if r.driver == "postgres" {
		row = "ctid"
	}
	jobs := make([]retention.Job, 0, len(tables))
	for _, t := range tables {
		where := t.At + " < ?"
		if t.Where != "" {
			where += " AND " + t.Where
		}
		query := fmt.Sprintf(`DELETE FROM %s WHERE %s IN (SELECT %s FROM %s WHERE %s LIMIT %d)`, t.Table, row, row, t.Table, where, recordsBatch)
		jobs = append(jobs, retention.Purge(t.Table, ttl, func(ctx context.Context, cutoff time.Time) (n int64, err error) {
			err = r.executor.Run(ctx, PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
				res, err := db.ExecContext(ctx, db.Rebind(query), cutoff.UTC())
				if err != nil {
					return err
				}
				n, err = res.RowsAffected()
				return err
			})
			return n, err
		}))
	}
	return jobs
}
