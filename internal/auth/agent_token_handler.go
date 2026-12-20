package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// AgentTokenHandler serves a project's agent tokens
// (/api/projects/{project_id}/agent-tokens). Every operation is open to a
// viewer; a project admin sees and revokes every token in the project,
// anyone else only their own.
type AgentTokenHandler struct {
	tokens security.AgentTokenManager
	users  security.UserDirectory
}

// NewAgentTokenHandler builds the handler. users resolves holder names and
// may be nil.
func NewAgentTokenHandler(tokens security.AgentTokenManager, users security.UserDirectory) *AgentTokenHandler {
	return &AgentTokenHandler{tokens: tokens, users: users}
}

// RegisterRoutes mounts the routes on a project-scoped group (project.Require).
func (h *AgentTokenHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/agent-tokens", h.list)
	rg.POST("/agent-tokens", h.create)
	rg.DELETE("/agent-tokens/:token_id", h.revoke)
}

// CreateAgentTokenRequest is the body of POST /agent-tokens. ExpiresInDays
// defaults to security.AgentTokenDefaultDays when omitted.
type CreateAgentTokenRequest struct {
	Name          string `json:"name" binding:"required"`
	Role          string `json:"role" binding:"required"`
	ExpiresInDays *int   `json:"expires_in_days"`
}

// AgentTokenResponse is the API shape of an agent token. It never carries
// the secret or its hash.
type AgentTokenResponse struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Role          string     `json:"role"`
	DisplayPrefix string     `json:"display_prefix"`
	UserID        string     `json:"user_id"`
	Username      string     `json:"username"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	Expired       bool       `json:"expired"`
}

// AgentTokenCreated is the 201 body of POST /agent-tokens, the only
// response that carries a token's secret.
type AgentTokenCreated struct {
	AgentToken AgentTokenResponse `json:"agent_token"`
	Secret     string             `json:"secret"`
}

func (h *AgentTokenHandler) list(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	identity, _ := security.IdentityFromContext(c.Request.Context())
	holder := ""
	if projectContext.Role < security.ProjectRoleAdmin {
		holder = identity.ID
	}
	tokens, err := h.tokens.ListAgentTokens(c.Request.Context(), projectContext.ID, holder)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	out := make([]AgentTokenResponse, len(tokens))
	for i, token := range tokens {
		out[i] = h.response(c, token)
	}
	c.JSON(http.StatusOK, out)
}

func (h *AgentTokenHandler) create(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	identity, _ := security.IdentityFromContext(c.Request.Context())
	var req CreateAgentTokenRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	role, err := security.ParseProjectRole(req.Role)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	days := security.AgentTokenDefaultDays
	if req.ExpiresInDays != nil {
		days = *req.ExpiresInDays
	}
	token, secret, err := h.tokens.CreateAgentToken(c.Request.Context(), identity, projectContext.ID, security.CreateAgentTokenInput{
		Name:          req.Name,
		Role:          role,
		ExpiresInDays: days,
	})
	switch {
	case errors.Is(err, security.ErrAgentTokenInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case errors.Is(err, security.ErrAgentTokenForbidden):
		security.RespondForbidden(c, err.Error())
		return
	case errors.Is(err, security.ErrAgentTokenNameTaken):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil:
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusCreated, AgentTokenCreated{AgentToken: h.response(c, token), Secret: secret})
}

func (h *AgentTokenHandler) revoke(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	identity, _ := security.IdentityFromContext(c.Request.Context())
	token, err := h.tokens.GetAgentToken(c.Request.Context(), projectContext.ID, c.Param("token_id"))
	// Another holder's token is not found for a caller who is not a
	// project admin.
	visible := token != nil && (projectContext.Role >= security.ProjectRoleAdmin || token.UserID == identity.ID)
	if httpx.LookupFailed(c, err, visible, "agent token not found") {
		return
	}
	if err := h.tokens.DeleteAgentToken(c.Request.Context(), projectContext.ID, token.ID); err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *AgentTokenHandler) response(c *gin.Context, t *security.AgentToken) AgentTokenResponse {
	out := AgentTokenResponse{
		ID:            t.ID,
		Name:          t.Name,
		Role:          t.Role.String(),
		DisplayPrefix: t.DisplayPrefix,
		UserID:        t.UserID,
		CreatedAt:     t.CreatedAt,
		ExpiresAt:     t.ExpiresAt,
		LastUsedAt:    t.LastUsedAt,
		Expired:       !time.Now().Before(t.ExpiresAt),
	}
	if h.users != nil {
		if user, err := h.users.GetUser(c.Request.Context(), t.UserID); err == nil && user != nil {
			out.Username = user.Username
		}
	}
	return out
}
