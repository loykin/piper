package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/auth"
)

// SessionRepoSuite runs over the control plane: a session round-trips by its
// token hash; DeleteExpired removes exactly the sessions past their expiry,
// of every user, and keeps a live one, revoked or not; ExpireBy only moves an
// expiry earlier; Revoke also ends the user's just-rotated sessions.
func SessionRepoSuite(t *testing.T, users auth.UserRepository, sessions auth.SessionRepository) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	newUser := func() string {
		u := &auth.User{ID: uuid.NewString(), Username: "session-" + uuid.NewString()[:8], PasswordHash: "hash", CreatedAt: now, UpdatedAt: now}
		if err := users.Create(ctx, u); err != nil {
			t.Fatalf("create user: %v", err)
		}
		return u.ID
	}
	create := func(userID string, expires time.Time) *auth.Session {
		s := &auth.Session{ID: uuid.NewString(), UserID: userID, RefreshTokenHash: uuid.NewString(), ExpiresAt: expires, CreatedAt: now.Add(-48 * time.Hour)}
		if err := sessions.Create(ctx, s); err != nil {
			t.Fatalf("create session: %v", err)
		}
		return s
	}
	alice, bob := newUser(), newUser()
	live := create(alice, now.Add(time.Hour))
	revoked := create(alice, now.Add(time.Hour))
	if err := sessions.Revoke(ctx, revoked, now); err != nil {
		t.Fatal(err)
	}
	expired := []*auth.Session{create(alice, now.Add(-time.Minute)), create(bob, now.Add(-24*time.Hour))}

	if err := sessions.DeleteExpired(ctx); err != nil {
		t.Fatalf("DeleteExpired: %v", err)
	}
	for _, s := range expired {
		if got, err := sessions.GetByTokenHash(ctx, s.RefreshTokenHash); err != nil || got != nil {
			t.Fatalf("expired session after DeleteExpired = %+v, %v; want nil, nil", got, err)
		}
	}
	if got, err := sessions.GetByTokenHash(ctx, live.RefreshTokenHash); err != nil || got == nil || got.ID != live.ID || got.UserID != alice || got.RevokedAt != nil || !got.ExpiresAt.Equal(live.ExpiresAt) || !got.CreatedAt.Equal(live.CreatedAt) {
		t.Fatalf("live session = %+v, %v; want %+v", got, err, live)
	}
	if got, err := sessions.GetByTokenHash(ctx, revoked.RefreshTokenHash); err != nil || got == nil || got.RevokedAt == nil {
		t.Fatalf("revoked, unexpired session = %+v, %v; want it kept", got, err)
	}

	stored := func(s *auth.Session) *auth.Session {
		t.Helper()
		got, err := sessions.GetByTokenHash(ctx, s.RefreshTokenHash)
		if err != nil || got == nil {
			t.Fatalf("session = %+v, %v", got, err)
		}
		return got
	}
	// A rotation ends the session at its first use plus the overlap; later
	// refreshes with the same token, and one on a session about to end
	// anyway, change nothing.
	rotated := create(alice, now.Add(time.Hour))
	end := now.Add(auth.RotationOverlap)
	for _, at := range []time.Time{end, end.Add(5 * time.Second), end.Add(time.Minute)} {
		if err := sessions.ExpireBy(ctx, rotated.ID, at); err != nil {
			t.Fatal(err)
		}
		if got := stored(rotated); !got.ExpiresAt.Equal(end) || got.RevokedAt != nil {
			t.Fatalf("after ExpireBy(%s) the session ends %s, revoked %v; want %s, not revoked", at, got.ExpiresAt, got.RevokedAt, end)
		}
	}
	if got := stored(live); !got.ExpiresAt.Equal(live.ExpiresAt) {
		t.Fatalf("ExpireBy moved another session's expiry to %s", got.ExpiresAt)
	}

	// Logging one session out ends it and the one it replaced, not the user's
	// other sessions or another user's.
	current := create(alice, now.Add(time.Hour))
	bobRotated := create(bob, end)
	if err := sessions.Revoke(ctx, current, now); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		session *auth.Session
		revoked bool
	}{"logged out": {current, true}, "just rotated": {rotated, true}, "other session": {live, false}, "other user's": {bobRotated, false}} {
		if got := stored(tc.session); (got.RevokedAt != nil) != tc.revoked {
			t.Errorf("%s session revoked_at = %v, want revoked %v", name, got.RevokedAt, tc.revoked)
		}
	}
	if err := sessions.RevokeAll(ctx, bob); err != nil {
		t.Fatal(err)
	}
	if stored(bobRotated).RevokedAt == nil {
		t.Error("RevokeAll left a just-rotated session")
	}
	// A sign-in that fails may name no user.
	for _, a := range []auth.LoginAttempt{{UserID: alice, Username: "alice", Success: true}, {Username: "nobody", FailureReason: "unknown"}} {
		a.ID, a.AttemptedAt = uuid.NewString(), now
		if err := sessions.RecordLoginAttempt(ctx, &a); err != nil {
			t.Errorf("RecordLoginAttempt(%+v): %v", a, err)
		}
	}
}
