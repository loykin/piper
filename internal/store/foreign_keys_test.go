package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	"github.com/loykin/piper/internal/store/controlstore/sqlite"
	"github.com/loykin/piper/internal/store/execstore"
)

// Regression test for the SQLite driver silently ignoring the schema's
// `ON DELETE CASCADE` because the connection never enabled
// `PRAGMA foreign_keys` (see openPlane's DSN). Deleting a project or a user
// must actually take its dependent rows with it, not just remove the parent
// row and leave orphans behind — asserting the response/error alone can't
// catch this class of bug because it never creates child rows in the first
// place.
func TestSQLiteForeignKeyCascadeOnDelete(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })

	t.Run("deleting a project cascades to its credentials", func(t *testing.T) {
		proj := &project.Project{ID: "cascade-project", Name: "cascade-project"}
		if err := repos.Project.Create(ctx, proj.ID); err != nil {
			t.Fatalf("create project: %v", err)
		}
		meta := &credential.Metadata{ProjectID: proj.ID, Name: "github", Kind: credential.KindGeneric, Keys: []string{"token"}}
		if err := repos.Credential.Create(ctx, meta, []byte("secret")); err != nil {
			t.Fatalf("create credential: %v", err)
		}

		if err := repos.Project.Delete(ctx, proj.ID); err != nil {
			t.Fatalf("delete project: %v", err)
		}

		if got, err := repos.Credential.Get(ctx, proj.ID, "github"); err != nil || got != nil {
			t.Fatalf("credential survived project deletion: got=%#v err=%v", got, err)
		}
	})

	t.Run("deleting a user cascades to its project memberships", func(t *testing.T) {
		proj := &project.Project{ID: "membership-project", Name: "membership-project"}
		if err := control.Directory.Create(ctx, proj); err != nil {
			t.Fatalf("create project: %v", err)
		}
		users := sqlite.NewUserRepo(control.Executor(), store.PrimarySource)
		members := sqlite.NewMemberRepo(control.Executor(), store.PrimarySource)

		user := &auth.User{ID: "cascade-user", Username: "cascade-user", PasswordHash: "hash"}
		if err := users.Create(ctx, user); err != nil {
			t.Fatalf("create user: %v", err)
		}
		now := time.Now().UTC()
		if err := members.Add(ctx, &security.ProjectMember{ProjectID: proj.ID, UserID: user.ID, Role: "member", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatalf("add project member: %v", err)
		}

		if err := users.Delete(ctx, user.ID); err != nil {
			t.Fatalf("delete user: %v", err)
		}

		// A missing row is (nil, nil) by repository convention.
		if got, err := members.Get(ctx, proj.ID, user.ID); got != nil || err != nil {
			t.Fatalf("project membership survived user deletion: got=%#v err=%v, want nil, nil", got, err)
		}
	})
}

// TestProjectMembersReferenceDirectory: project_members belongs to the
// control plane's directory entry (no cross-plane foreign key): a membership
// needs the entry, and deleting the entry removes its memberships.
func TestProjectMembersReferenceDirectory(t *testing.T) {
	ctx := context.Background()
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	users := sqlite.NewUserRepo(control.Executor(), store.PrimarySource)
	members := sqlite.NewMemberRepo(control.Executor(), store.PrimarySource)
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

// TestPlaneMigrationsAreDisjoint: each plane's SQLite database holds only its
// own tables and its own goose version table.
func TestPlaneMigrationsAreDisjoint(t *testing.T) {
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	tables := func(c store.Conn) map[string]bool {
		rows, err := c.DB().Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		out := map[string]bool{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			out[name] = true
		}
		return out
	}
	controlTables, executionTables := tables(control.Conn), tables(repos.Conn)
	for _, name := range []string{"project_directory", "project_members", "users", "auth_sessions", "agent_tokens", "login_history", "federation_members", "federation_audit_events", "goose_control_version"} {
		if !controlTables[name] || executionTables[name] {
			t.Errorf("%s: control=%v execution=%v, want control only", name, controlTables[name], executionTables[name])
		}
	}
	for _, name := range []string{"projects", "runs", "steps", "uploads", "pipeline_templates", "viewers", "credentials", "logs", "run_metrics", "goose_execution_version"} {
		if controlTables[name] || !executionTables[name] {
			t.Errorf("%s: control=%v execution=%v, want execution only", name, controlTables[name], executionTables[name])
		}
	}
}

// TestProjectDeleteDoesNotCascadeToHistory is the deliberate counterpart to
// TestSQLiteForeignKeyCascadeOnDelete's credential case: notebook_history/
// service_history are append-only audit logs (BA in the adversarial QA
// review — deleting a project used to wipe its entire notebook/service
// history via ON DELETE CASCADE the moment FK enforcement was actually
// turned on). They have no project foreign key; project_id is a plain tag, and retention.
// NotebookHistoryTTL/ServiceHistoryTTL (internal/retention) is the only
// lifecycle policy for these rows. Deleting the project they reference must
// not touch them.
func TestProjectDeleteDoesNotCascadeToHistory(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	proj := &project.Project{ID: "history-survives-project", Name: "history-survives-project"}
	if err := repos.Project.Create(ctx, proj.ID); err != nil {
		t.Fatalf("create project: %v", err)
	}
	recordNotebookRun(t, repos, proj.ID, "nb")
	if err := repos.Serving.AppendHistory(ctx, &serving.Service{ProjectID: proj.ID, Name: "svc", Status: "stopped", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("append service history: %v", err)
	}

	if err := repos.Project.Delete(ctx, proj.ID); err != nil {
		t.Fatalf("delete project: %v", err)
	}

	nbHist, err := repos.Notebook.ListHistory(ctx, proj.ID, history.Filter{})
	if err != nil {
		t.Fatalf("list notebook history: %v", err)
	}
	if len(nbHist) != 1 {
		t.Fatalf("notebook_history did not survive project deletion: got %d rows, want 1", len(nbHist))
	}

	svcHist, err := repos.Serving.ListHistory(ctx, proj.ID, history.Filter{})
	if err != nil {
		t.Fatalf("list service history: %v", err)
	}
	if len(svcHist) != 1 {
		t.Fatalf("service_history did not survive project deletion: got %d rows, want 1", len(svcHist))
	}
}
