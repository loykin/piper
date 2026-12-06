//go:build integration

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/store"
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
	shared := store.DBConfig{Driver: "postgres", DSN: dsn}
	runtime := execplane.RuntimeConfig{Type: RuntimeBaremetal}
	a := newTestApp(t, Config{OutputDir: t.TempDir(), DB: DBConfig{Control: shared, Execution: shared}, Runtime: runtime})
	router := a.Handler(nil)

	if rec := postProject(router, "shared-dsn", ""); rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d: %s", rec.Code, rec.Body.String())
	}
	// The directory entry answers on the Home, the Local Member's own row
	// lets its project API answer.
	if rec := serve(router, http.MethodGet, "/api/projects/shared-dsn", ""); rec.Code != http.StatusOK {
		t.Fatalf("directory entry = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := serve(router, http.MethodGet, "/api/projects/shared-dsn/runs", ""); rec.Code != http.StatusOK {
		t.Fatalf("execution row = %d: %s", rec.Code, rec.Body.String())
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/shared-dsn", nil))
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := serve(router, http.MethodGet, "/api/projects/shared-dsn", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("directory entry after delete = %d: %s", rec.Code, rec.Body.String())
	}
	// A restart on the same database finds both planes migrated.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	again := newTestApp(t, Config{OutputDir: t.TempDir(), DB: DBConfig{Control: shared, Execution: shared}, Runtime: runtime})
	if rec := serve(again.Handler(nil), http.MethodGet, "/api/projects/default", ""); rec.Code != http.StatusOK {
		t.Fatalf("default directory entry after restart = %d: %s", rec.Code, rec.Body.String())
	}
}
