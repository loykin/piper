package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	sqliterepo "github.com/loykin/piper/internal/store/controlstore/sqlite"
	"github.com/loykin/piper/internal/store/repotest"
)

func TestUserRepoUsernameRoundTrip(t *testing.T) {
	repos, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = repos.Close() })

	repo := sqliterepo.NewUserRepo(repos.Executor(), store.PrimarySource)
	now := time.Now().UTC()
	want := &auth.User{
		ID:           "user-1",
		Username:     "pipeline-operator",
		PasswordHash: "hash",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.Create(context.Background(), want); err != nil {
		t.Fatalf("create user: %v", err)
	}
	got, err := repo.GetByUsername(context.Background(), want.Username)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if got.ID != want.ID || got.Username != want.Username {
		t.Fatalf("user = %#v, want id=%q username=%q", got, want.ID, want.Username)
	}
}

func TestDirectoryRepo_SQLite(t *testing.T) {
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	repotest.DirectoryRepoSuite(t, control.Directory)
}

func TestFederationRepo_SQLite(t *testing.T) {
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	repotest.FederationRepoSuite(t, control.Federation, control.Directory)
}

func TestAgentTokenRepo_SQLite(t *testing.T) {
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	exec := control.Executor()
	repotest.AgentTokenRepoSuite(t, control.Directory,
		sqliterepo.NewUserRepo(exec, store.PrimarySource),
		sqliterepo.NewMemberRepo(exec, store.PrimarySource),
		sqliterepo.NewAgentTokenRepo(exec, store.PrimarySource))
}

func TestUserAndSessionRepos_SQLite(t *testing.T) {
	control, err := controlstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	exec := control.Executor()
	repotest.UserRepoSuite(t, sqliterepo.NewUserRepo(exec, store.PrimarySource))
	repotest.SessionRepoSuite(t, sqliterepo.NewUserRepo(exec, store.PrimarySource), sqliterepo.NewSessionRepo(exec, store.PrimarySource))
}
