package federation

import (
	"net/http"
	"strconv"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/membertunnel"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/security"
)

type Handler struct {
	repo       Repository
	homeID     string
	authorizer security.Authorizer
	connection func(memberID string) membertunnel.Connection
}

// NewHandler serves the Home's federation directory. connection reports a
// Member's live connection state; its owner is the Home's routing (the
// Local Member, the tunnel server for remote Members).
func NewHandler(repo Repository, homeID string, authorizer security.Authorizer, connection func(memberID string) membertunnel.Connection) *Handler {
	return &Handler{repo: repo, homeID: homeID, authorizer: authorizer, connection: connection}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	admin := rg.Group("/federation", h.requireSystemAdmin())
	admin.GET("/members", h.listMembers)
	admin.GET("/audit-events", h.listAuditEvents)
}

func (h *Handler) requireSystemAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if h.authorizer == nil {
			c.Next()
			return
		}
		identity, _ := security.IdentityFromContext(c.Request.Context())
		if err := h.authorizer.AuthorizeSystem(c.Request.Context(), identity); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"error": "system admin required"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// listMembers answers the directory with each Member's connection state,
// joined from memory after the page is read. With limit it answers one page
// and X-Total-Count.
func (h *Handler) listMembers(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	members, err := h.repo.ListMembers(c.Request.Context(), h.homeID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.repo.CountMembers(c.Request.Context(), h.homeID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	out := make([]MemberResponse, 0, len(members))
	for _, member := range members {
		out = append(out, NewMemberResponse(member, h.connection(member.ID)))
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) listAuditEvents(c *gin.Context) {
	limit := 100
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be between 1 and 500"})
			return
		}
		limit = parsed
	}
	events, err := h.repo.ListAuditEvents(c.Request.Context(), h.homeID, limit)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewAuditEventResponses(events))
}
