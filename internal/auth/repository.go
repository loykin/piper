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
	// List returns accounts ordered by created_at. limit 0 means no limit
	// (return everything); offset is only meaningful when limit > 0.
	List(ctx context.Context, limit, offset int) ([]*User, error)
	// Count returns the total number of accounts, ignoring limit/offset.
	Count(ctx context.Context) (int, error)
	Update(ctx context.Context, u *User) error
	Delete(ctx context.Context, id string) error
}

// SessionRepository manages auth sessions.
type SessionRepository interface {
	Create(ctx context.Context, s *Session) error
	// GetByTokenHash returns (nil, nil) when no session has hash.
	GetByTokenHash(ctx context.Context, hash string) (*Session, error)
	Revoke(ctx context.Context, id string, at time.Time) error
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
