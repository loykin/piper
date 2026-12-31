package store

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jmoiron/sqlx"
)

// spacePart is how many pages one statement of ReleaseSpace returns: with one
// connection to a SQLite file everything else waits for it, some 20 ms.
const spacePart = 1000

// truncateLog moves the write-ahead log into the file, whose size changes only
// then.
const truncateLog = `PRAGMA wal_checkpoint(TRUNCATE)`

// returnsSpace makes a SQLite file able to give back the pages of deleted rows.
// The mode of an existing file changes only through one VACUUM, which needs as
// much free disk as the file has data. Without it the server works all the same,
// and the pages are only used again; the next start tries again.
func returnsSpace(ctx context.Context, db *sqlx.DB, plane Plane) error {
	var mode int
	if err := db.GetContext(ctx, &mode, `PRAGMA auto_vacuum`); err != nil {
		return err
	}
	if mode == 2 {
		return nil
	}
	var size int64
	if err := db.GetContext(ctx, &size, `SELECT page_count*page_size FROM pragma_page_count(), pragma_page_size()`); err != nil {
		return err
	}
	large := size > 64<<20
	if large {
		slog.Info("the database file is rewritten once, so that it can shrink", "plane", plane, "bytes", size)
	}
	for _, statement := range []string{`PRAGMA auto_vacuum=INCREMENTAL`, `VACUUM`, truncateLog} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	if large {
		slog.Info("the database file is rewritten", "plane", plane)
	}
	return nil
}

// Space is what the file of a SQLite database takes.
type Space struct {
	Bytes int64
	// Free is the part of it that deleted rows left.
	Free int64
	// Kept is why Free is not given back to the disk; nil when it is.
	Kept error
}

// Space of a PostgreSQL database has only its size: the server reuses what is
// free itself.
func (r Conn) Space(ctx context.Context) (Space, error) {
	out := Space{Kept: r.keepsSpace}
	err := r.executor.Run(ctx, PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		if r.driver == "postgres" {
			return db.GetContext(ctx, &out.Bytes, `SELECT pg_database_size(current_database())`)
		}
		return db.QueryRowContext(ctx, `SELECT page_count*page_size, freelist_count*page_size FROM pragma_page_count(), pragma_page_size(), pragma_freelist_count()`).Scan(&out.Bytes, &out.Free)
	})
	return out, err
}

// ReleaseSpace gives the disk back what deleted rows left, and returns how many
// bytes. It works in parts, so that requests go on between them. PostgreSQL does
// it itself, as far as it does.
func (r Conn) ReleaseSpace(ctx context.Context) (int64, error) {
	if r.driver == "postgres" || r.keepsSpace != nil {
		return 0, nil
	}
	before, err := r.Space(ctx)
	if err != nil || before.Free == 0 {
		return 0, err
	}
	for left := before.Free; left > 0; {
		if err := r.executor.Run(ctx, PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
			_, err := db.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, spacePart))
			return err
		}); err != nil {
			return 0, err
		}
		now, err := r.Space(ctx)
		if err != nil {
			return 0, err
		}
		if now.Free >= left {
			break
		}
		left = now.Free
	}
	if err := r.executor.Run(ctx, PrimarySource, func(ctx context.Context, db *sqlx.DB) error {
		_, err := db.ExecContext(ctx, truncateLog)
		return err
	}); err != nil {
		return 0, err
	}
	after, err := r.Space(ctx)
	return before.Bytes - after.Bytes, err
}
