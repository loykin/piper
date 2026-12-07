//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	pgrepo "github.com/loykin/piper/internal/store/controlstore/postgres"
	"github.com/loykin/piper/internal/store/execstore"
)

// TestPlaneMigrations_Postgres applies each plane's migration set alone to an
// empty database, both sets to one database, and both again (a restart).
func TestPlaneMigrations_Postgres(t *testing.T) {
	ctx := context.Background()
	dsn := startPostgres(t, ctx)
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	for _, name := range []string{"control_only", "execution_only"} {
		if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
			t.Fatalf("create database %s: %v", name, err)
		}
	}

	control, err := controlstore.Open(store.DBConfig{Driver: "postgres", DSN: withDatabase(t, dsn, "control_only")})
	if err != nil {
		t.Fatalf("control set on an empty database: %v", err)
	}
	requireTables(t, control.DB(), []string{"project_directory", "project_members", "users", "goose_control_version"}, []string{"projects", "runs", "goose_execution_version"})
	_ = control.Close()

	execution, err := execstore.Open(store.DBConfig{Driver: "postgres", DSN: withDatabase(t, dsn, "execution_only")})
	if err != nil {
		t.Fatalf("execution set on an empty database: %v", err)
	}
	requireTables(t, execution.DB(), []string{"projects", "runs", "uploads", "goose_execution_version"}, []string{"project_directory", "users", "goose_control_version"})
	_ = execution.Close()

	for round := 0; round < 2; round++ {
		shared, sharedRepos := openBoth(t, dsn)
		requireTables(t, shared.DB(), []string{"project_directory", "projects", "runs", "users", "goose_control_version", "goose_execution_version"}, nil)
		_ = shared.Close()
		_ = sharedRepos.Close()
	}
}

// TestSharedDSNPlanesWork_Postgres: with one DSN for both planes, a directory
// entry and the execution row of the same project are separate rows with one
// writer each; deleting one leaves the other.
func TestSharedDSNPlanesWork_Postgres(t *testing.T) {
	ctx := context.Background()
	control, repos := openPostgresPlanes(t, ctx)
	const id = "shared-dsn"
	if err := repos.Project.Create(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := control.Directory.Create(ctx, &project.Project{ID: id, Name: id, OwnerMemberID: project.LocalMemberID}); err != nil {
		t.Fatal(err)
	}
	if err := repos.Project.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if entry, err := control.Directory.Get(ctx, id); err != nil || entry == nil {
		t.Fatalf("directory entry after the execution row's delete = %#v, %v", entry, err)
	}
	if err := control.Directory.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if entry, err := control.Directory.Get(ctx, id); err != nil || entry != nil {
		t.Fatalf("directory entry after delete = %#v, %v", entry, err)
	}
}

// TestProjectMembersReferenceDirectory_Postgres: project_members belongs to
// the directory entry; deleting it removes the memberships.
func TestProjectMembersReferenceDirectory_Postgres(t *testing.T) {
	ctx := context.Background()
	control, _ := openPostgresPlanes(t, ctx)
	users := pgrepo.NewUserRepo(control.Executor(), store.PrimarySource)
	members := pgrepo.NewMemberRepo(control.Executor(), store.PrimarySource)
	now := time.Now().UTC()
	if err := users.Create(ctx, &auth.User{ID: "u1", Username: "u1", PasswordHash: "h", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := members.Add(ctx, &security.ProjectMember{ProjectID: "missing", UserID: "u1", Role: "member", CreatedAt: now, UpdatedAt: now}); err == nil {
		t.Fatal("membership of a project with no directory entry was accepted")
	}
	if err := control.Directory.Create(ctx, &project.Project{ID: "p1", Name: "p1"}); err != nil {
		t.Fatal(err)
	}
	if err := members.Add(ctx, &security.ProjectMember{ProjectID: "p1", UserID: "u1", Role: "member", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := control.Directory.Delete(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	if got, err := members.Get(ctx, "p1", "u1"); err != nil || got != nil {
		t.Fatalf("membership after the directory delete = %#v, %v", got, err)
	}
}

func openBoth(t *testing.T, dsn string) (*controlstore.Repos, *execstore.Repos) {
	t.Helper()
	control, err := controlstore.Open(store.DBConfig{Driver: "postgres", DSN: dsn})
	if err != nil {
		t.Fatalf("control set: %v", err)
	}
	repos, err := execstore.Open(store.DBConfig{Driver: "postgres", DSN: dsn})
	if err != nil {
		_ = control.Close()
		t.Fatalf("execution set beside the control set: %v", err)
	}
	return control, repos
}

func withDatabase(t *testing.T, dsn, name string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func requireTables(t *testing.T, db *sql.DB, present, absent []string) {
	t.Helper()
	rows, err := db.Query(`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		have[name] = true
	}
	for _, name := range present {
		if !have[name] {
			t.Errorf("table %s missing; have %s", name, keys(have))
		}
	}
	for _, name := range absent {
		if have[name] {
			t.Errorf("table %s present, want it only in the other plane", name)
		}
	}
}

func keys(m map[string]bool) string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return strings.Join(out, ",")
}
