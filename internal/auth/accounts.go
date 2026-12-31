package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/security"
)

// MinPasswordLength holds wherever a password is set: the first admin,
// sign-up, the Users page, a change, a reset and `piper user`.
const MinPasswordLength = 8

// MaxPendingAccounts bounds the sign-ups that wait for an admin, as anybody
// who reaches the server can send one.
const MaxPendingAccounts = 100

// checkUsername normalizes username and refuses one no account may have.
func checkUsername(username string) (string, error) {
	username = normalizeUsername(username)
	switch {
	case username == "":
		return "", fmt.Errorf("%w: username is required", security.ErrUserInvalid)
	case len(username) > 128:
		return "", fmt.Errorf("%w: username must be at most 128 characters", security.ErrUserInvalid)
	case strings.ContainsAny(username, " \t\r\n"):
		return "", fmt.Errorf("%w: username must not contain whitespace", security.ErrUserInvalid)
	}
	return username, nil
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// newPasswordHash is the one way to a stored password.
func newPasswordHash(password string) (string, error) {
	if len(password) < MinPasswordLength {
		return "", fmt.Errorf("%w: password must be at least %d characters", security.ErrUserInvalid, MinPasswordLength)
	}
	hash, err := hashPassword(password)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return hash, nil
}

// create stores a new account; u carries its flags.
func (p *Provider) create(ctx context.Context, username, password string, u User) (*security.User, error) {
	username, err := checkUsername(username)
	if err != nil {
		return nil, err
	}
	hash, err := newPasswordHash(password)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	u.ID, u.Username, u.PasswordHash = uuid.NewString(), username, hash
	u.CreatedAt, u.UpdatedAt = now, now
	if err := p.users.Create(ctx, &u); errors.Is(err, security.ErrUsernameTaken) {
		return nil, fmt.Errorf("%w: %q", security.ErrUsernameTaken, username)
	} else if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return userView(&u), nil
}

// CreateUser creates an account that can sign in at once.
func (p *Provider) CreateUser(ctx context.Context, input security.CreateUserInput) (*security.User, error) {
	return p.create(ctx, input.Username, input.Password, User{
		SystemAdmin:        input.SystemAdmin,
		MustChangePassword: input.MustChangePassword,
	})
}

// SignUpEnabled reports whether people can ask for an account themselves.
func (p *Provider) SignUpEnabled() bool { return p.cfg.SignUp }

// SignUp creates an account that waits for a system admin (ApproveUser).
// It refuses while there is no account at all: the first one is the admin's,
// and any other would end the first-run setup without an admin.
func (p *Provider) SignUp(ctx context.Context, username, password string) (*security.User, error) {
	if !p.cfg.SignUp {
		return nil, fmt.Errorf("%w: sign-up is turned off", security.ErrSignUpClosed)
	}
	p.accounts.Lock()
	defer p.accounts.Unlock()
	total, err := p.users.Count(ctx)
	if err != nil {
		return nil, fmt.Errorf("count users: %w", err)
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: the admin account does not exist yet", security.ErrSignUpClosed)
	}
	pending, err := p.users.CountPending(ctx)
	if err != nil {
		return nil, fmt.Errorf("count pending users: %w", err)
	}
	if pending >= MaxPendingAccounts {
		return nil, fmt.Errorf("%w: too many accounts wait for approval, ask an admin", security.ErrSignUpClosed)
	}
	return p.create(ctx, username, password, User{Pending: true})
}

// change loads a user, applies fn and stores the result. Every change of an
// existing account goes through it: p.accounts makes the read, the
// last-admin check and the write one step.
func (p *Provider) change(ctx context.Context, id string, fn func(*User) error) (*User, error) {
	p.accounts.Lock()
	defer p.accounts.Unlock()
	u, err := p.users.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("look up user: %w", err)
	}
	if u == nil {
		return nil, security.ErrUserNotFound
	}
	before := *u
	if err := fn(u); err != nil {
		return nil, err
	}
	if canAdminister(&before) && !canAdminister(u) {
		if err := p.requireOtherAdmin(ctx, id); err != nil {
			return nil, err
		}
	}
	if err := p.users.Update(ctx, u); err != nil {
		return nil, fmt.Errorf("update user: %w", err)
	}
	return u, nil
}

// canAdminister reports whether u can sign in as a system admin.
func canAdminister(u *User) bool { return u.SystemAdmin && !u.Disabled && !u.Pending }

// requireOtherAdmin refuses with ErrLastAdmin when nobody but id can
// administer the server. Without an admin nobody can add one, and without
// any account the first-run setup would open to whoever comes first.
func (p *Provider) requireOtherAdmin(ctx context.Context, id string) error {
	users, err := p.users.List(ctx, security.PeopleFilter{})
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	for _, u := range users.Items {
		if u.ID != id && canAdminister(u) {
			return nil
		}
	}
	return security.ErrLastAdmin
}

// UpdateUser changes the named fields of an account. Disabling ends its
// sessions, so enabling it again asks for the password.
func (p *Provider) UpdateUser(ctx context.Context, id string, input security.UpdateUserInput) (*security.User, error) {
	u, err := p.change(ctx, id, func(u *User) error {
		if input.SystemAdmin != nil {
			u.SystemAdmin = *input.SystemAdmin
		}
		if input.Disabled != nil {
			u.Disabled = *input.Disabled
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		if err := p.sessions.RevokeAll(ctx, id); err != nil {
			return nil, fmt.Errorf("revoke sessions: %w", err)
		}
	}
	return userView(u), nil
}

// ApproveUser lets an account that signed up in. Approving one that does not
// wait changes nothing.
func (p *Provider) ApproveUser(ctx context.Context, id string) (*security.User, error) {
	u, err := p.change(ctx, id, func(u *User) error {
		u.Pending = false
		return nil
	})
	if err != nil {
		return nil, err
	}
	return userView(u), nil
}

// ResetPassword sets a password for somebody who cannot sign in and ends
// their sessions. temporary makes them choose their own at the next sign-in.
func (p *Provider) ResetPassword(ctx context.Context, id, password string, temporary bool) error {
	hash, err := newPasswordHash(password)
	if err != nil {
		return err
	}
	if _, err := p.change(ctx, id, func(u *User) error {
		u.PasswordHash = hash
		u.MustChangePassword = temporary
		return nil
	}); err != nil {
		return err
	}
	if err := p.sessions.RevokeAll(ctx, id); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return nil
}

// ChangePassword replaces the password of a signed-in user who knows the
// current one. It ends their sessions everywhere and returns a new one for
// the caller.
func (p *Provider) ChangePassword(ctx context.Context, id, current, next string) (*LoginResult, error) {
	u, err := p.change(ctx, id, func(u *User) error {
		if !verifyPassword(current, u.PasswordHash) {
			return security.ErrWrongPassword
		}
		if next == current {
			return fmt.Errorf("%w: the new password must differ from the current one", security.ErrUserInvalid)
		}
		hash, err := newPasswordHash(next)
		if err != nil {
			return err
		}
		u.PasswordHash = hash
		u.MustChangePassword = false
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := p.sessions.RevokeAll(ctx, id); err != nil {
		return nil, fmt.Errorf("revoke sessions: %w", err)
	}
	return p.createSession(ctx, u)
}

// DeleteUser deletes an account with its sessions and memberships; one that
// is not there is no error.
func (p *Provider) DeleteUser(ctx context.Context, id string) error {
	p.accounts.Lock()
	defer p.accounts.Unlock()
	u, err := p.users.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("look up user: %w", err)
	}
	if u == nil {
		return nil
	}
	if canAdminister(u) {
		if err := p.requireOtherAdmin(ctx, id); err != nil {
			return err
		}
	}
	if err := p.sessions.RevokeAll(ctx, id); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return p.users.Delete(ctx, id)
}
