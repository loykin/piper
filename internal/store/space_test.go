package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
)

func fill(t *testing.T, db *sqlx.DB) {
	t.Helper()
	for _, statement := range []string{
		`CREATE TABLE big (id INTEGER PRIMARY KEY, data BLOB)`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<3000) INSERT INTO big SELECT i, randomblob(4000) FROM n`,
		`DELETE FROM big WHERE id>300`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func size(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func TestReleaseSpace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	open := func() Conn {
		conn, err := Open(DBConfig{Path: path}, PlaneControl)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	conn := open()
	fill(t, conn.SQLX())
	before, err := conn.Space(t.Context())
	if err != nil || before.Free < 8<<20 || before.Kept != nil {
		t.Fatalf("before = %+v, %v", before, err)
	}
	released, err := conn.ReleaseSpace(t.Context())
	if err != nil || released < before.Free { // and the pages that said which were free
		t.Fatalf("released %d, %v; want %d", released, err, before.Free)
	}
	if got := size(t, path); got != before.Bytes-released {
		t.Errorf("file = %d, want %d", got, before.Bytes-released)
	}
	if got := size(t, path+"-wal"); got != 0 {
		t.Errorf("write-ahead log = %d", got)
	}
	if again, err := conn.ReleaseSpace(t.Context()); err != nil || again != 0 {
		t.Errorf("again = %d, %v", again, err)
	}
	_ = conn.Close()
	conn = open()
	defer func() { _ = conn.Close() }()
	var rows int
	if err := conn.SQLX().Get(&rows, `SELECT COUNT(*) FROM big`); err != nil || rows != 300 {
		t.Errorf("rows = %d, %v", rows, err)
	}
}

// oldFile is a database as earlier versions made it, and its size.
func oldFile(t *testing.T) (path string, db *sqlx.DB, bytes int64) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "x.db")
	db, err := sqlx.Connect("sqlite", path+"?_journal=WAL&_timeout=50")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := Migrate(context.Background(), db, "sqlite", PlaneControl); err != nil {
		t.Fatal(err)
	}
	fill(t, db)
	if _, err := db.Exec(truncateLog); err != nil {
		t.Fatal(err)
	}
	return path, db, size(t, path)
}

func TestAnOlderFileLearnsToShrink(t *testing.T) {
	path, db, old := oldFile(t)
	_ = db.Close()
	conn, err := Open(DBConfig{Path: path}, PlaneControl)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if got := size(t, path); got > old/2 {
		t.Errorf("file %d, was %d", got, old)
	}
	if _, err := conn.SQLX().Exec(`DELETE FROM big`); err != nil {
		t.Fatal(err)
	}
	if released, err := conn.ReleaseSpace(t.Context()); err != nil || released < 1<<20 {
		t.Errorf("released = %d, %v", released, err)
	}
}

// Whatever keeps the file from being rewritten, a full disk or a lock, is told
// and nothing more: the data is as it was.
func TestAFileThatCannotBeRewritten(t *testing.T) {
	path, _, old := oldFile(t)
	busy, err := sqlx.Connect("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	if _, err := busy.Exec(`BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	db, err := sqlx.Connect("sqlite", path+"?_timeout=50")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	kept := returnsSpace(t.Context(), db, PlaneControl)
	if kept == nil || size(t, path) != old {
		t.Errorf("kept = %v, file %d, was %d", kept, size(t, path), old)
	}
	var rows int
	if err := db.Get(&rows, `SELECT COUNT(*) FROM big`); err != nil || rows != 300 {
		t.Errorf("rows = %d, %v", rows, err)
	}
}
