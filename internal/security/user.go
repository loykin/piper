package security

import (
	"context"
	"errors"
	"github.com/loykin/piper/internal/listing"
)

// User is the application-facing representation of a user account.
type User struct {
	ID          string
	Username    string
	DisplayName string
	SystemAdmin bool
	Disabled    bool
	// Pending: signed up, not approved by an admin yet.
	Pending bool
	// MustChangePassword: somebody else chose the password.
	MustChangePassword bool
}

// CreateUserInput contains fields supported by Piper's built-in user manager.
type CreateUserInput struct {
	Username    string
	Password    string
	DisplayName string
	SystemAdmin bool
	// MustChangePassword makes the user choose their own password at the
	// first sign-in.
	MustChangePassword bool
}

// UpdateUserInput names the fields to change; nil leaves one as it is.
type UpdateUserInput struct {
	SystemAdmin *bool
	Disabled    *bool
}

// PeopleFilter constrains a list of users or members.
type PeopleFilter struct {
	IDs []string // only these user ids; none is everybody
	listing.Query
}

// UserDirectory provides read-only user discovery.
type UserDirectory interface {
	// GetUser returns (nil, nil) when there is no such user.
	GetUser(ctx context.Context, userID string) (*User, error)
	// ListUsers returns accounts the ones that wait for approval first,
	// then newest first.
	ListUsers(ctx context.Context, f PeopleFilter) (listing.Page[*User], error)
	// CountUsers returns the total number of accounts.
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
	// ErrUserNotFound is a change to an account that does not exist (404).
	ErrUserNotFound = errors.New("user not found")
	// ErrLastAdmin is a change that would leave no system admin who can
	// sign in (409).
	ErrLastAdmin = errors.New("this is the only active system admin; make another user a system admin first")
	// ErrWrongPassword is a password change without the current one (403).
	ErrWrongPassword = errors.New("the current password is not correct")
	// ErrSignUpClosed is a sign-up the server does not accept now (409).
	ErrSignUpClosed = errors.New("sign-up is not available")
)

// UserManager provides optional user lifecycle management.
// SSO deployments commonly omit this capability. CreateUser refuses a
// request with ErrUserInvalid or ErrUsernameTaken; any other error is an
// internal failure.
type UserManager interface {
	CreateUser(ctx context.Context, input CreateUserInput) (*User, error)
	// UpdateUser, ApproveUser and ResetPassword refuse a missing user with
	// ErrUserNotFound; UpdateUser and DeleteUser refuse with ErrLastAdmin.
	UpdateUser(ctx context.Context, userID string, input UpdateUserInput) (*User, error)
	// ApproveUser lets an account that signed up in.
	ApproveUser(ctx context.Context, userID string) (*User, error)
	// ResetPassword ends the user's sessions; a temporary password must be
	// changed at the next sign-in.
	ResetPassword(ctx context.Context, userID, password string, temporary bool) error
	DeleteUser(ctx context.Context, userID string) error
}
