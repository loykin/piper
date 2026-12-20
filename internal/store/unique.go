package store

import (
	"errors"

	"github.com/lib/pq"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// postgresUniqueViolation is Postgres's SQLSTATE for a unique-constraint
// violation.
const postgresUniqueViolation = "23505"

// IsUniqueViolation reports whether err is a unique-constraint violation
// (a UNIQUE index or primary key) from either driver: SQLite's extended
// codes SQLITE_CONSTRAINT_UNIQUE (2067) and SQLITE_CONSTRAINT_PRIMARYKEY
// (1555), Postgres's 23505. A repository maps it to its domain's conflict
// error; it is the one place either driver's code is read.
func IsUniqueViolation(err error) bool {
	var pgErr *pq.Error
	if errors.As(err, &pgErr) {
		return pgErr.Code == postgresUniqueViolation
	}
	var liteErr *sqlite.Error
	if errors.As(err, &liteErr) {
		code := liteErr.Code()
		return code == sqlite3.SQLITE_CONSTRAINT_UNIQUE || code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
	}
	return false
}
