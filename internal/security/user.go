package security

import (
	"context"
	"errors"
)

// User is the application-facing representation of a user account.
type User struct {
	ID          string
	Username    string
	DisplayName string
	SystemAdmin bool
	Disabled    bool
}

// CreateUserInput contains fields supported by Piper's built-in user manager.
type CreateUserInput struct {
	Username    string
	Password    string
	DisplayName string
	SystemAdmin bool
}

// UserDirectory provides read-only user discovery.
type UserDirectory interface {
	// GetUser returns (nil, nil) when there is no such user.
	GetUser(ctx context.Context, userID string) (*User, error)
	// ListUsers returns accounts ordered by created_at. limit 0 means no
	// limit (return everything); offset is only meaningful when limit > 0.
	ListUsers(ctx context.Context, limit, offset int) ([]*User, error)
	// CountUsers returns the total number of accounts, ignoring limit/offset.
	CountUsers(ctx context.Context) (int, error)
}

// UserLookup resolves an exact login username without exposing the full user
// directory. Project administrators use this capability when adding members.
type UserLookup interface {
	// FindUser returns (nil, nil) when there is no such user.
	FindUser(ctx context.Context, username string) (*User, error)
}

var (
	// ErrUserInvalid is a create request the server refuses as malformed
	// (400).
	ErrUserInvalid = errors.New("invalid user")
	// ErrUsernameTaken is a username another account has (409).
	ErrUsernameTaken = errors.New("username already in use")
)

// UserManager provides optional user lifecycle management.
// SSO deployments commonly omit this capability. CreateUser refuses a
// request with ErrUserInvalid or ErrUsernameTaken; any other error is an
// internal failure.
type UserManager interface {
	CreateUser(ctx context.Context, input CreateUserInput) (*User, error)
	DeleteUser(ctx context.Context, userID string) error
}
