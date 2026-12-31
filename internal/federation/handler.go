package federation

import (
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
	admin := rg.Group("/federation", security.RequireSystemAdmin(h.authorizer))
	admin.GET("/members", h.listMembers)
	admin.GET("/audit-events", h.listAuditEvents)
}

// listMembers answers the directory with each Member's connection state,
// joined from memory after the page is read.
func (h *Handler) listMembers(c *gin.Context) {
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.repo.ListMembers(c.Request.Context(), h.homeID, q)
	httpx.WriteList(c, page, err, func(members []*Member) []MemberResponse {
		out := make([]MemberResponse, 0, len(members))
		for _, member := range members {
			out = append(out, NewMemberResponse(member, h.connection(member.ID)))
		}
		return out
	})
}

func (h *Handler) listAuditEvents(c *gin.Context) {
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.repo.ListAuditEvents(c.Request.Context(), h.homeID, q)
	httpx.WriteList(c, page, err, NewAuditEventResponses)
}
