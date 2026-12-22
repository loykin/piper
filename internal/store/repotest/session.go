package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/auth"
)

// SessionRepoSuite runs over the control plane: a session round-trips by its
// token hash, and DeleteExpired removes exactly the sessions past their
// expiry, of every user; a live session stays, revoked or not.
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
	if err := sessions.Revoke(ctx, revoked.ID, now); err != nil {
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
}
