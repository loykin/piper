package security

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// AgentTokenPrefix starts every agent token secret. The Home's MCP route
// reads a bearer credential with this prefix as an agent token; every other
// route reads only the session credential, so an agent token anywhere else
// answers 401 (docs/design/mcp-access-tokens.md).
const AgentTokenPrefix = "piper_agent_"

// IsAgentToken reports whether r carries an agent token as its bearer
// credential.
func IsAgentToken(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+AgentTokenPrefix)
}

// ProjectScope limits an identity to one project and a role ceiling. It is
// set on an identity derived from an agent token; the Authorizer applies it
// (another project → no access; the role is min(membership, MaxRole)).
type ProjectScope struct {
	ProjectID string
	MaxRole   ProjectRole
	TokenID   string
}

// AgentToken is the application-facing view of an agent token: a
// long-lived credential a user creates for themselves in one project so an
// AI agent can call that project's MCP endpoint as them, with at most Role.
// It never carries the secret or its hash.
type AgentToken struct {
	ID            string
	ProjectID     string
	UserID        string
	Name          string
	Role          ProjectRole
	DisplayPrefix string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	LastUsedAt    *time.Time
}

// CreateAgentTokenInput is what a user chooses for a new agent token.
type CreateAgentTokenInput struct {
	Name          string
	Role          ProjectRole
	ExpiresInDays int
}

// Agent token expiry bounds, in days.
const (
	AgentTokenMinDays     = 1
	AgentTokenMaxDays     = 365
	AgentTokenDefaultDays = 90
)

var (
	// ErrAgentTokenInvalid is a create request the server refuses as
	// malformed (400).
	ErrAgentTokenInvalid = errors.New("invalid agent token request")
	// ErrAgentTokenForbidden is a create the caller may not make: no
	// membership, or a role above the caller's own (403).
	ErrAgentTokenForbidden = errors.New("agent token not allowed")
	// ErrAgentTokenNameTaken is a name the holder already uses in the
	// project (409).
	ErrAgentTokenNameTaken = errors.New("agent token name already in use")
)

// AgentAuthenticator establishes the identity of a request that carries an
// agent token. The identity is the token's holder, never a system admin,
// with a ProjectScope. A token it does not accept is a *RefusedError (401);
// any other error is an internal failure (500). It never returns (nil, nil).
type AgentAuthenticator interface {
	AuthenticateAgent(ctx context.Context, r *http.Request) (*Identity, error)
}

// AgentTokenManager is the capability required by the agent token HTTP API.
type AgentTokenManager interface {
	// CreateAgentToken issues a token in projectID held by identity. It
	// returns the token and its secret; the secret is never stored or
	// returned again.
	CreateAgentToken(ctx context.Context, identity *Identity, projectID string, input CreateAgentTokenInput) (*AgentToken, string, error)
	// ListAgentTokens returns projectID's tokens, newest first; userID ""
	// means every holder's.
	ListAgentTokens(ctx context.Context, projectID, userID string) ([]*AgentToken, error)
	// GetAgentToken returns (nil, nil) when projectID has no token id.
	GetAgentToken(ctx context.Context, projectID, id string) (*AgentToken, error)
	// DeleteAgentToken revokes a token: the row is deleted.
	DeleteAgentToken(ctx context.Context, projectID, id string) error
}
