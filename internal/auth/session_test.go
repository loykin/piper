package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/security"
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

// TestRefreshOverlap: a refresh token works again for RotationOverlap after
// its first use, so two tabs that refresh with the same cookie stay signed
// in; the window starts at the first use and is never extended. Logout and
// revoke-all end a session inside its window at once.
func TestRefreshOverlap(t *testing.T) {
	f := newAgentFixture(t)
	ctx := context.Background()
	alice := f.user(t, "alice", false, nil)
	login := func() string {
		t.Helper()
		result, err := f.provider.Login(ctx, "alice", "password-alice")
		if err != nil {
			t.Fatal(err)
		}
		return result.RefreshToken
	}
	refresh := func(what, token string) string {
		t.Helper()
		result, err := f.provider.Refresh(ctx, token)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return result.RefreshToken
	}
	refused := func(what, token string) {
		t.Helper()
		if _, err := f.provider.Refresh(ctx, token); !security.Refused(err) {
			t.Fatalf("%s: err = %v, want a refusal", what, err)
		}
	}
	// age moves the session that ends first d closer to its end, as time
	// passing would.
	age := func(d time.Duration) {
		t.Helper()
		var id string
		var expires time.Time
		if err := f.control.DB().QueryRow(`SELECT id, expires_at FROM auth_sessions ORDER BY expires_at LIMIT 1`).Scan(&id, &expires); err != nil {
			t.Fatal(err)
		}
		if _, err := f.control.DB().Exec(`UPDATE auth_sessions SET expires_at=? WHERE id=?`, expires.UTC().Add(-d), id); err != nil {
			t.Fatal(err)
		}
	}

	first := login()
	second := refresh("first refresh", first)
	age(6 * time.Second)
	refresh("second tab, 6 s later", first)
	age(6 * time.Second)
	refused("the old token 12 s after its first use", first)
	refresh("the token the first refresh issued", second)

	old := login()
	current := refresh("refresh", old)
	if err := f.provider.Logout(ctx, current); err != nil {
		t.Fatal(err)
	}
	refused("the logged-out token", current)
	refused("the token it replaced, inside its window", old)

	old = login()
	current = refresh("refresh", old)
	if err := f.provider.RevokeAllSessions(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	refused("a revoked token", current)
	refused("the token it replaced, inside its window", old)
}
