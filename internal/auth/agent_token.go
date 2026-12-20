package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/security"
)

// agentTokenPrefixLen is how many characters after security.AgentTokenPrefix
// are kept as the display prefix.
const agentTokenPrefixLen = 8

// agentTokenTouchInterval is how stale last_used_at may get before an
// authentication moves it.
const agentTokenTouchInterval = time.Minute

var (
	_ security.AgentAuthenticator = (*Provider)(nil)
	_ security.AgentTokenManager  = (*Provider)(nil)
)

// AuthenticateAgent reads an agent token from the Authorization header. The
// token must exist, be unexpired and be held by an enabled user. The
// identity is the holder with SystemAdmin false and a ProjectScope; the
// Authorizer applies the scope.
func (p *Provider) AuthenticateAgent(ctx context.Context, r *http.Request) (*security.Identity, error) {
	secret := bearerToken(r)
	if !strings.HasPrefix(secret, security.AgentTokenPrefix) {
		return nil, errors.New("invalid agent token")
	}
	token, err := p.agentTokens.GetByHash(ctx, hashToken(secret))
	if err != nil {
		return nil, fmt.Errorf("look up agent token: %w", err)
	}
	if token == nil {
		return nil, errors.New("invalid agent token")
	}
	now := time.Now().UTC()
	if !now.Before(token.ExpiresAt) {
		return nil, errors.New("agent token expired")
	}
	role, err := security.ParseProjectRole(token.Role)
	if err != nil {
		return nil, fmt.Errorf("agent token role: %w", err)
	}
	u, err := p.users.GetByID(ctx, token.UserID)
	if err != nil || u == nil || u.Disabled {
		return nil, errors.New("user not found or disabled")
	}
	if err := p.agentTokens.TouchLastUsed(ctx, token.ID, now, now.Add(-agentTokenTouchInterval)); err != nil {
		return nil, fmt.Errorf("record agent token use: %w", err)
	}
	return &security.Identity{
		ID:           u.ID,
		Username:     u.Username,
		ProjectScope: &security.ProjectScope{ProjectID: token.ProjectID, MaxRole: role, TokenID: token.ID},
	}, nil
}

// CreateAgentToken issues a token held by identity in projectID. identity
// must be a member of the project (a system admin who is not a member must
// add themselves first), and the role may not exceed the membership's.
func (p *Provider) CreateAgentToken(ctx context.Context, identity *security.Identity, projectID string, input security.CreateAgentTokenInput) (*security.AgentToken, string, error) {
	if identity == nil {
		return nil, "", fmt.Errorf("%w: authentication required", security.ErrAgentTokenForbidden)
	}
	name, err := agentTokenName(input.Name)
	if err != nil {
		return nil, "", err
	}
	if input.ExpiresInDays < security.AgentTokenMinDays || input.ExpiresInDays > security.AgentTokenMaxDays {
		return nil, "", fmt.Errorf("%w: expires_in_days must be between %d and %d", security.ErrAgentTokenInvalid, security.AgentTokenMinDays, security.AgentTokenMaxDays)
	}
	member, err := p.members.Get(ctx, projectID, identity.ID)
	if err != nil {
		return nil, "", err
	}
	if member == nil {
		return nil, "", fmt.Errorf("%w: only a project member can create an agent token; add yourself to the project first", security.ErrAgentTokenForbidden)
	}
	memberRole, err := security.ParseProjectRole(member.Role)
	if err != nil {
		return nil, "", err
	}
	if input.Role > memberRole {
		return nil, "", fmt.Errorf("%w: role %s is above your project role %s", security.ErrAgentTokenForbidden, input.Role, memberRole)
	}
	random, err := randomToken(32)
	if err != nil {
		return nil, "", err
	}
	secret := security.AgentTokenPrefix + random
	now := time.Now().UTC()
	token := &AgentToken{
		ID:            uuid.NewString(),
		ProjectID:     projectID,
		UserID:        identity.ID,
		Name:          name,
		Role:          input.Role.String(),
		TokenHash:     hashToken(secret),
		DisplayPrefix: random[:agentTokenPrefixLen],
		CreatedAt:     now,
		ExpiresAt:     now.AddDate(0, 0, input.ExpiresInDays),
	}
	if err := p.agentTokens.Create(ctx, token); errors.Is(err, security.ErrAgentTokenNameTaken) {
		return nil, "", fmt.Errorf("%w: %q", security.ErrAgentTokenNameTaken, name)
	} else if err != nil {
		return nil, "", fmt.Errorf("create agent token: %w", err)
	}
	view, err := agentTokenView(token)
	if err != nil {
		return nil, "", err
	}
	return view, secret, nil
}

// agentTokenNameMaxLen is the longest token name, in characters.
const agentTokenNameMaxLen = 128

// agentTokenName is the one check of a token name: trimmed, non-empty, at
// most agentTokenNameMaxLen characters, and free of control characters and
// bidirectional formatting characters, which would reorder how the name
// reads in a list of other holders' tokens.
func agentTokenName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("%w: name is required", security.ErrAgentTokenInvalid)
	}
	if utf8.RuneCountInString(name) > agentTokenNameMaxLen {
		return "", fmt.Errorf("%w: name must be at most %d characters", security.ErrAgentTokenInvalid, agentTokenNameMaxLen)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return "", fmt.Errorf("%w: name must not contain control or text-direction characters", security.ErrAgentTokenInvalid)
		}
	}
	return name, nil
}

func (p *Provider) ListAgentTokens(ctx context.Context, projectID, userID string) ([]*security.AgentToken, error) {
	tokens, err := p.agentTokens.List(ctx, projectID, userID)
	if err != nil {
		return nil, err
	}
	out := make([]*security.AgentToken, len(tokens))
	for i, token := range tokens {
		if out[i], err = agentTokenView(token); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (p *Provider) GetAgentToken(ctx context.Context, projectID, id string) (*security.AgentToken, error) {
	token, err := p.agentTokens.Get(ctx, projectID, id)
	if err != nil || token == nil {
		return nil, err
	}
	return agentTokenView(token)
}

func (p *Provider) DeleteAgentToken(ctx context.Context, projectID, id string) error {
	return p.agentTokens.Delete(ctx, projectID, id)
}

func agentTokenView(t *AgentToken) (*security.AgentToken, error) {
	role, err := security.ParseProjectRole(t.Role)
	if err != nil {
		return nil, fmt.Errorf("agent token %q: %w", t.ID, err)
	}
	return &security.AgentToken{
		ID:            t.ID,
		ProjectID:     t.ProjectID,
		UserID:        t.UserID,
		Name:          t.Name,
		Role:          role,
		DisplayPrefix: t.DisplayPrefix,
		CreatedAt:     t.CreatedAt,
		ExpiresAt:     t.ExpiresAt,
		LastUsedAt:    t.LastUsedAt,
	}, nil
}
