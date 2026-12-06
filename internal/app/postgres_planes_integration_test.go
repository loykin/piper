//go:build integration

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// The bundled process with one PostgreSQL DSN for both planes: each plane
// migrates its own tables with its own version table, and a project
// create/delete writes both.
func TestBundledProcessWithOneSharedPostgresDSN(t *testing.T) {
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("piper"),
		tcpostgres.WithUsername("piper"),
		tcpostgres.WithPassword("piper"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() { _ = ctr.Terminate(ctx) })
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	shared := DatabaseConfig{Driver: "postgres", DSN: dsn}
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), DB: DBConfig{Control: shared, Execution: shared}})
	router := p.newRouter(nil, homeRouting{})

	if rec := postProject(router, "shared-dsn", ""); rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d: %s", rec.Code, rec.Body.String())
	}
	if row, err := p.repos.Project.Get(ctx, "shared-dsn"); err != nil || row == nil {
		t.Fatalf("execution row = %+v, %v", row, err)
	}
	if entry, err := p.control.Directory.Get(ctx, "shared-dsn"); err != nil || entry == nil {
		t.Fatalf("directory entry = %+v, %v", entry, err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/shared-dsn", nil))
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d: %s", rec.Code, rec.Body.String())
	}
	if row, err := p.repos.Project.Get(ctx, "shared-dsn"); err != nil || row != nil {
		t.Fatalf("execution row after delete = %+v, %v", row, err)
	}
	if entry, err := p.control.Directory.Get(ctx, "shared-dsn"); err != nil || entry != nil {
		t.Fatalf("directory entry after delete = %+v, %v", entry, err)
	}

	// A restart on the same database finds both planes migrated.
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	again := newTestPiper(t, Config{OutputDir: t.TempDir(), DB: DBConfig{Control: shared, Execution: shared}})
	if entry, err := again.control.Directory.Get(ctx, "default"); err != nil || entry == nil {
		t.Fatalf("default directory entry after restart = %+v, %v", entry, err)
	}
}
