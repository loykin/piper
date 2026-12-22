// Package auth provides Piper's built-in authentication capabilities.
// It implements password login, request authentication, authorization, user
// management, project membership and agent tokens using Argon2id password
// hashing, HMAC-SHA256 signed JWTs, and opaque refresh and agent tokens
// stored as SHA-256 hashes.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/security"
)

// Config holds configuration for the built-in auth provider.
type Config struct {
	// SigningKey is the HMAC key used to sign access JWTs. Required.
	SigningKey []byte
	// Issuer is the JWT iss claim value. Defaults to "piper".
	Issuer string
	// AccessTTL is how long an access token lives. Default: 15 minutes.
	AccessTTL time.Duration
	// RefreshTTL is how long a refresh token lives. Default: 7 days.
	RefreshTTL time.Duration
}

func (c *Config) withDefaults() {
	if c.Issuer == "" {
		c.Issuer = "piper"
	}
	if c.AccessTTL == 0 {
		c.AccessTTL = 15 * time.Minute
	}
	if c.RefreshTTL == 0 {
		c.RefreshTTL = 7 * 24 * time.Hour
	}
}

// Provider implements Piper's built-in authentication and identity capabilities.
type Provider struct {
	cfg         Config
	users       UserRepository
	members     security.ProjectMemberRepository
	sessions    SessionRepository
	agentTokens AgentTokenRepository
}

var (
	_ LoginProvider                    = (*Provider)(nil)
	_ security.Authenticator           = (*Provider)(nil)
	_ security.Authorizer              = (*Provider)(nil)
	_ security.UserDirectory           = (*Provider)(nil)
	_ security.UserLookup              = (*Provider)(nil)
	_ security.UserManager             = (*Provider)(nil)
	_ security.ProjectMemberManager    = (*Provider)(nil)
	_ security.UserMembershipDirectory = (*Provider)(nil)
)

// LoginProvider implements the built-in login and session protocol. Login
// and Refresh refuse the caller with a *security.RefusedError; any other
// error is an internal failure.
type LoginProvider interface {
	Login(ctx context.Context, username, password string) (*LoginResult, error)
	Refresh(ctx context.Context, refreshToken string) (*LoginResult, error)
	Logout(ctx context.Context, refreshToken string) error
	RevokeAllSessions(ctx context.Context, userID string) error
	AccessTTL() time.Duration
}

// New creates a Provider. All four repositories are required.
func New(cfg Config, users UserRepository, members security.ProjectMemberRepository, sessions SessionRepository, agentTokens AgentTokenRepository) *Provider {
	cfg.withDefaults()
	if len(cfg.SigningKey) == 0 {
		panic("auth.Provider: SigningKey must not be empty")
	}
	return &Provider{cfg: cfg, users: users, members: members, sessions: sessions, agentTokens: agentTokens}
}

// ── security.Authenticator / security.Authorizer ──────────────────────────

// Authenticate reads the access JWT from Authorization header or the piper_access cookie.
func (p *Provider) Authenticate(ctx context.Context, r *http.Request) (*security.Identity, error) {
	token := bearerToken(r)
	if token == "" {
		if c, err := r.Cookie(security.AccessCookie); err == nil {
			token = c.Value
		}
	}
	if token == "" {
		return nil, nil // anonymous request
	}
	claims, err := parseAccessToken(token, p.cfg.SigningKey)
	if err != nil {
		return nil, &security.RefusedError{Reason: "invalid access token: " + err.Error()}
	}
	u, err := p.enabledUser(ctx, claims.UserID)
	if err != nil {
		return nil, err
	}
	return userToIdentity(u), nil
}

// enabledUser loads the user a credential belongs to, and refuses a user who
// is gone or disabled.
func (p *Provider) enabledUser(ctx context.Context, id string) (*User, error) {
	u, err := p.users.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("look up user: %w", err)
	}
	if u == nil || u.Disabled {
		return nil, &security.RefusedError{Reason: "user not found or disabled"}
	}
	return u, nil
}

// ListProjectRoles returns identity's memberships. A scoped identity (an
// agent token) sees only its project, at most at its role ceiling.
func (p *Provider) ListProjectRoles(ctx context.Context, identity *security.Identity) (map[string]security.ProjectRole, error) {
	if identity == nil {
		return nil, nil
	}
	memberships, err := p.members.ListByUser(ctx, identity.ID)
	if err != nil {
		return nil, err
	}
	roles := make(map[string]security.ProjectRole, len(memberships))
	for _, m := range memberships {
		if scope := identity.ProjectScope; scope != nil && m.ProjectID != scope.ProjectID {
			continue
		}
		role, err := security.ParseProjectRole(m.Role)
		if err != nil {
			return nil, fmt.Errorf("project %q membership: %w", m.ProjectID, err)
		}
		roles[m.ProjectID] = scopedRole(identity, role)
	}
	return roles, nil
}

// ProjectRole resolves identity's role in projectID: admin for a system
// admin, else the membership's role. A scoped identity (an agent token) has
// no access outside its project, and its role is min(membership, ceiling),
// read at each call so a demotion or removal applies at once.
func (p *Provider) ProjectRole(ctx context.Context, identity *security.Identity, projectID string) (security.ProjectRole, error) {
	if identity == nil {
		return 0, &security.RefusedError{Reason: "authentication required"}
	}
	if scope := identity.ProjectScope; scope != nil && scope.ProjectID != projectID {
		return 0, noProjectAccess(projectID)
	}
	if identity.SystemAdmin {
		return security.ProjectRoleAdmin, nil
	}
	m, err := p.members.Get(ctx, projectID, identity.ID)
	if err != nil {
		return 0, fmt.Errorf("look up membership: %w", err)
	}
	if m == nil {
		return 0, noProjectAccess(projectID)
	}
	role, err := security.ParseProjectRole(m.Role)
	if err != nil {
		return 0, fmt.Errorf("project %q membership: %w", projectID, err)
	}
	return scopedRole(identity, role), nil
}

func noProjectAccess(projectID string) error {
	return &security.RefusedError{Reason: fmt.Sprintf("no access to project %q", projectID)}
}

// scopedRole caps role at identity's scope ceiling, if any.
func scopedRole(identity *security.Identity, role security.ProjectRole) security.ProjectRole {
	if scope := identity.ProjectScope; scope != nil && scope.MaxRole < role {
		return scope.MaxRole
	}
	return role
}

func (p *Provider) AuthorizeSystem(_ context.Context, identity *security.Identity) error {
	if identity == nil {
		return &security.RefusedError{Reason: "authentication required"}
	}
	if !identity.SystemAdmin {
		return &security.RefusedError{Reason: "system admin required"}
	}
	return nil
}

// ── Login / Refresh / Logout ──────────────────────────────────────────────

// LoginResult holds the tokens returned on successful login.
type LoginResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
	User         *User
}

// Login authenticates with username+password and issues a new session.
func (p *Provider) Login(ctx context.Context, username, password string) (*LoginResult, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	attempt := &LoginAttempt{
		ID:          uuid.NewString(),
		Username:    username,
		AttemptedAt: time.Now().UTC(),
	}
	record := func(success bool, reason string) {
		attempt.Success = success
		attempt.FailureReason = reason
		_ = p.sessions.RecordLoginAttempt(ctx, attempt)
	}
	u, err := p.users.GetByUsername(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("look up user: %w", err)
	}
	if u == nil {
		record(false, "invalid_credentials")
		return nil, &security.RefusedError{Reason: "invalid credentials"}
	}
	attempt.UserID = u.ID
	if u.Disabled {
		record(false, "account_disabled")
		return nil, &security.RefusedError{Reason: "account disabled"}
	}
	if !verifyPassword(password, u.PasswordHash) {
		record(false, "invalid_credentials")
		return nil, &security.RefusedError{Reason: "invalid credentials"}
	}
	result, err := p.createSession(ctx, u)
	if err != nil {
		record(false, "session_creation_failed")
		return nil, err
	}
	record(true, "")
	return result, nil
}

// Refresh rotates a refresh token: it issues a new access+refresh pair and
// ends the old session RotationOverlap from its first use, so two tabs that
// refresh with the same cookie both get a session. The expiry check above
// everything else decides whether an old token still works.
func (p *Provider) Refresh(ctx context.Context, refreshToken string) (*LoginResult, error) {
	hash := hashToken(refreshToken)
	s, err := p.sessions.GetByTokenHash(ctx, hash)
	if err != nil {
		return nil, fmt.Errorf("look up session: %w", err)
	}
	if s == nil {
		return nil, &security.RefusedError{Reason: "invalid refresh token"}
	}
	if s.RevokedAt != nil {
		return nil, &security.RefusedError{Reason: "session revoked"}
	}
	if time.Now().After(s.ExpiresAt) {
		return nil, &security.RefusedError{Reason: "session expired"}
	}

	if err := p.sessions.ExpireBy(ctx, s.ID, time.Now().UTC().Add(RotationOverlap)); err != nil {
		return nil, fmt.Errorf("end old session: %w", err)
	}
	u, err := p.enabledUser(ctx, s.UserID)
	if err != nil {
		return nil, err
	}
	return p.createSession(ctx, u)
}

// Logout ends the session of the given refresh token at once, together with
// the session it has just replaced (SessionRepository.Revoke).
func (p *Provider) Logout(ctx context.Context, refreshToken string) error {
	hash := hashToken(refreshToken)
	s, err := p.sessions.GetByTokenHash(ctx, hash)
	if err != nil {
		return fmt.Errorf("look up session: %w", err)
	}
	if s == nil {
		return nil
	}
	return p.sessions.Revoke(ctx, s, time.Now().UTC())
}

// ── User management ───────────────────────────────────────────────────────

// MinPasswordLength is enforced for every account creation path — the
// first-admin bootstrap screen, the admin Users page, and `piper user
// create` — so the most privileged account is never the weakest one.
const MinPasswordLength = 8

// CreateUser creates a new user account.
func (p *Provider) CreateUser(ctx context.Context, input security.CreateUserInput) (*security.User, error) {
	username := strings.ToLower(strings.TrimSpace(input.Username))
	if username == "" {
		return nil, fmt.Errorf("%w: username is required", security.ErrUserInvalid)
	}
	if len(username) > 128 {
		return nil, fmt.Errorf("%w: username must be at most 128 characters", security.ErrUserInvalid)
	}
	if strings.ContainsAny(username, " \t\r\n") {
		return nil, fmt.Errorf("%w: username must not contain whitespace", security.ErrUserInvalid)
	}
	if len(input.Password) < MinPasswordLength {
		return nil, fmt.Errorf("%w: password must be at least %d characters", security.ErrUserInvalid, MinPasswordLength)
	}
	hash, err := hashPassword(input.Password)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	now := time.Now().UTC()
	u := &User{
		ID:           uuid.NewString(),
		Username:     username,
		PasswordHash: hash,
		SystemAdmin:  input.SystemAdmin,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := p.users.Create(ctx, u); errors.Is(err, security.ErrUsernameTaken) {
		return nil, fmt.Errorf("%w: %q", security.ErrUsernameTaken, username)
	} else if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return userView(u), nil
}

func (p *Provider) ListUsers(ctx context.Context, limit, offset int) ([]*security.User, error) {
	users, err := p.users.List(ctx, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*security.User, len(users))
	for i, user := range users {
		out[i] = userView(user)
	}
	return out, nil
}

func (p *Provider) CountUsers(ctx context.Context) (int, error) {
	return p.users.Count(ctx)
}

func (p *Provider) DeleteUser(ctx context.Context, id string) error {
	if err := p.sessions.RevokeAll(ctx, id); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return p.users.Delete(ctx, id)
}

func (p *Provider) RevokeAllSessions(ctx context.Context, userID string) error {
	return p.sessions.RevokeAll(ctx, userID)
}

func (p *Provider) GetUser(ctx context.Context, userID string) (*security.User, error) {
	user, err := p.users.GetByID(ctx, userID)
	if err != nil || user == nil {
		return nil, err
	}
	return userView(user), nil
}

func (p *Provider) FindUser(ctx context.Context, username string) (*security.User, error) {
	user, err := p.users.GetByUsername(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil || user == nil {
		return nil, err
	}
	return userView(user), nil
}

func (p *Provider) ListMembers(ctx context.Context, projectID string, limit, offset int) ([]*security.ProjectMember, error) {
	return p.members.ListByProject(ctx, projectID, limit, offset)
}

func (p *Provider) CountMembers(ctx context.Context, projectID string) (int, error) {
	return p.members.CountByProject(ctx, projectID)
}

func (p *Provider) ListUserMemberships(ctx context.Context, userID string) ([]*security.ProjectMember, error) {
	return p.members.ListByUser(ctx, userID)
}

func (p *Provider) AddMember(ctx context.Context, member *security.ProjectMember) error {
	return p.members.Add(ctx, member)
}

func (p *Provider) GetMember(ctx context.Context, projectID, userID string) (*security.ProjectMember, error) {
	return p.members.Get(ctx, projectID, userID)
}

func (p *Provider) UpdateMember(ctx context.Context, member *security.ProjectMember) error {
	return p.members.Update(ctx, member)
}

func (p *Provider) RemoveMember(ctx context.Context, projectID, userID string) error {
	return p.members.Remove(ctx, projectID, userID)
}

func (p *Provider) AccessTTL() time.Duration {
	return p.cfg.AccessTTL
}

// ── helpers ───────────────────────────────────────────────────────────────

// createSession issues a new session for a login or a refresh. It is the one
// place sessions are added, so it also deletes the expired ones: a refresh
// token whose session expired is refused whether or not the row is there.
func (p *Provider) createSession(ctx context.Context, u *User) (*LoginResult, error) {
	accessToken, err := issueAccessToken(u, p.cfg.SigningKey, p.cfg.Issuer, p.cfg.AccessTTL)
	if err != nil {
		return nil, fmt.Errorf("issue access token: %w", err)
	}
	refreshToken, err := randomToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate refresh token: %w", err)
	}
	if err := p.sessions.DeleteExpired(ctx); err != nil {
		return nil, fmt.Errorf("delete expired sessions: %w", err)
	}
	now := time.Now().UTC()
	s := &Session{
		ID:               uuid.NewString(),
		UserID:           u.ID,
		RefreshTokenHash: hashToken(refreshToken),
		ExpiresAt:        now.Add(p.cfg.RefreshTTL),
		CreatedAt:        now,
	}
	if err := p.sessions.Create(ctx, s); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return &LoginResult{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    s.ExpiresAt,
		User:         u,
	}, nil
}

func userToIdentity(u *User) *security.Identity {
	return &security.Identity{
		ID:          u.ID,
		Username:    u.Username,
		SystemAdmin: u.SystemAdmin,
	}
}

func userView(u *User) *security.User {
	return &security.User{
		ID:          u.ID,
		Username:    u.Username,
		SystemAdmin: u.SystemAdmin,
		Disabled:    u.Disabled,
	}
}

func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return ""
}
