package auth

import "time"

// User is the persisted user account.
type User struct {
	ID           string `db:"id"`
	Username     string `db:"username"`
	PasswordHash string `db:"password_hash"`
	SystemAdmin  bool   `db:"system_admin"`
	Disabled     bool   `db:"disabled"`
	// Pending: signed up, not approved by an admin yet; cannot sign in.
	Pending bool `db:"pending"`
	// MustChangePassword: somebody else chose the password; until it is
	// changed the user can do nothing else.
	MustChangePassword bool      `db:"must_change_password"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
}

// Session holds a refresh token (stored as a hash).
type Session struct {
	ID               string     `db:"id"`
	UserID           string     `db:"user_id"`
	RefreshTokenHash string     `db:"refresh_token_hash"`
	ExpiresAt        time.Time  `db:"expires_at"`
	RevokedAt        *time.Time `db:"revoked_at"`
	CreatedAt        time.Time  `db:"created_at"`
}

// LoginAttempt is an immutable authentication audit record.
type LoginAttempt struct {
	ID            string    `db:"id"`
	UserID        string    `db:"user_id"`
	Username      string    `db:"username"`
	Success       bool      `db:"success"`
	FailureReason string    `db:"failure_reason"`
	AttemptedAt   time.Time `db:"attempted_at"`
}

// AgentToken is the persisted agent token. The secret is stored only as
// TokenHash (SHA-256, as refresh tokens); DisplayPrefix is the first
// characters after security.AgentTokenPrefix, for recognition. Role is a
// ceiling: the effective role at each use is min(Role, the holder's
// membership role then).
type AgentToken struct {
	ID            string     `db:"id"`
	ProjectID     string     `db:"project_id"`
	UserID        string     `db:"user_id"`
	Name          string     `db:"name"`
	Role          string     `db:"role"`
	TokenHash     string     `db:"token_hash"`
	DisplayPrefix string     `db:"display_prefix"`
	CreatedAt     time.Time  `db:"created_at"`
	ExpiresAt     time.Time  `db:"expires_at"`
	LastUsedAt    *time.Time `db:"last_used_at"`
}
