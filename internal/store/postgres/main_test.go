//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/loykin/piper/internal/testutil/pgtest"
)

// server is the package's one PostgreSQL server; each test takes its own
// database on it (newDatabase).
var server *pgtest.Server

func TestMain(m *testing.M) {
	ctx := context.Background()
	s, err := pgtest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	server = s
	code := m.Run()
	_ = s.Close(ctx)
	os.Exit(code)
}

// newDatabase returns the DSN of an empty database for the calling test.
func newDatabase(t *testing.T) string {
	t.Helper()
	return server.NewDatabase(t)
}
