package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore/sqlite"
)

// Login and refresh, the only places a session is added, delete the expired
// ones and keep the live ones. An expired refresh token is refused both
// before and after its row is gone.
func TestCreatingASessionDeletesExpiredOnes(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	f.user(t, "alice", false, nil)
	exec := f.control.Executor()
	shortLived := auth.New(auth.Config{SigningKey: []byte("test-signing-key"), RefreshTTL: time.Nanosecond}, f.users,
		sqlite.NewMemberRepo(exec, store.PrimarySource), sqlite.NewSessionRepo(exec, store.PrimarySource), sqlite.NewAgentTokenRepo(exec, store.PrimarySource))
	addExpired := func() string {
		t.Helper()
		result, err := shortLived.Login(ctx, "alice", "password-alice")
		if err != nil {
			t.Fatal(err)
		}
		return result.RefreshToken
	}
	expiredRows := func() int {
		t.Helper()
		var n int
		if err := f.control.DB().QueryRow(`SELECT COUNT(*) FROM auth_sessions WHERE expires_at < ?`, time.Now().UTC()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	live, err := f.provider.Login(ctx, "alice", "password-alice")
	if err != nil {
		t.Fatal(err)
	}
	expired := addExpired()
	if n := expiredRows(); n != 1 {
		t.Fatalf("expired sessions stored = %d, want 1", n)
	}
	if _, err := f.provider.Refresh(ctx, expired); err == nil {
		t.Fatal("an expired refresh token was accepted while its row exists")
	}
	if _, err := f.provider.Login(ctx, "alice", "password-alice"); err != nil {
		t.Fatal(err)
	}
	if expiredRows() != 0 {
		t.Fatal("login kept the expired session")
	}
	if _, err := f.provider.Refresh(ctx, expired); err == nil {
		t.Fatal("an expired refresh token was accepted after its row was deleted")
	}

	addExpired()
	if _, err := f.provider.Refresh(ctx, live.RefreshToken); err != nil {
		t.Fatalf("the live session did not survive: %v", err)
	}
	if expiredRows() != 0 {
		t.Fatal("refresh kept the expired session")
	}
}
