package auth

import (
	"context"
	"time"
)

// UserRepository is the persistence interface for User records.
type UserRepository interface {
	// Create returns security.ErrUsernameTaken when another account has the
	// username.
	Create(ctx context.Context, u *User) error
	// GetByID and GetByUsername return (nil, nil) when there is no such user.
	GetByID(ctx context.Context, id string) (*User, error)
	GetByUsername(ctx context.Context, username string) (*User, error)
	// List returns accounts, the pending ones first, each part newest first. limit 0 means no limit
	// (return everything); offset is only meaningful when limit > 0.
	List(ctx context.Context, limit, offset int) ([]*User, error)
	// Count returns the total number of accounts, ignoring limit/offset.
	Count(ctx context.Context) (int, error)
	// CountPending returns the number of accounts that wait for approval.
	CountPending(ctx context.Context) (int, error)
	Update(ctx context.Context, u *User) error
	Delete(ctx context.Context, id string) error
}

// RotationOverlap is how long a refresh token still works after it was used:
// long enough for another tab of the same browser, which read the cookie
// before the first refresh replaced it.
const RotationOverlap = 10 * time.Second

// SessionRepository manages auth sessions. A session ends in one of two
// ways: it passes its expires_at (its lifetime ran out, or it was rotated),
// or revoked_at is set (logout, revoke-all).
type SessionRepository interface {
	Create(ctx context.Context, s *Session) error
	// GetByTokenHash returns (nil, nil) when no session has hash.
	GetByTokenHash(ctx context.Context, hash string) (*Session, error)
	// ExpireBy ends a session no later than at: one conditional UPDATE that
	// only ever moves expires_at earlier, so repeating it never extends a
	// session.
	ExpireBy(ctx context.Context, id string, at time.Time) error
	// Revoke ends s at once, and with it every session of the same user that
	// has at most RotationOverlap left: the ones a refresh has just replaced.
	Revoke(ctx context.Context, s *Session, at time.Time) error
	// RevokeAll ends every session of userID at once.
	RevokeAll(ctx context.Context, userID string) error
	// DeleteExpired deletes every session past its expiry, revoked or not.
	DeleteExpired(ctx context.Context) error
	RecordLoginAttempt(ctx context.Context, attempt *LoginAttempt) error
}

// AgentTokenRepository persists agent tokens. A row belongs to one
// membership (project_id, user_id) and is deleted with it.
type AgentTokenRepository interface {
	// Create returns security.ErrAgentTokenNameTaken when the holder
	// already has a token of that name in the project.
	Create(ctx context.Context, t *AgentToken) error
	// GetByHash returns (nil, nil) when no token has hash.
	GetByHash(ctx context.Context, hash string) (*AgentToken, error)
	// Get returns (nil, nil) when projectID has no token id.
	Get(ctx context.Context, projectID, id string) (*AgentToken, error)
	// List returns projectID's tokens, newest first; userID "" means every
	// holder's.
	List(ctx context.Context, projectID, userID string) ([]*AgentToken, error)
	Delete(ctx context.Context, projectID, id string) error
	// TouchLastUsed sets last_used_at to at when it is unset or older than
	// staleBefore: one conditional UPDATE.
	TouchLastUsed(ctx context.Context, id string, at, staleBefore time.Time) error
}
