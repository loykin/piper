package runrequest

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// Handler serves the review of requests. Only MCP creates them.
type Handler struct{ svc *Service }

// NewHandler creates a Handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterRoutes mounts the /run-requests routes.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/run-requests", h.list)
	routes.Viewer.GET("/run-requests/:id", h.get)
	routes.Member.POST("/run-requests/:id/cancel", h.act(h.svc.Cancel))
	routes.Admin.POST("/run-requests/:id/approve", h.act(h.svc.Approve))
	routes.Admin.POST("/run-requests/:id/deny", h.act(h.svc.Deny))
}

func writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrForbidden):
		httpx.Error(c, http.StatusForbidden, err.Error())
	case errors.Is(err, ErrDecided):
		httpx.Error(c, http.StatusConflict, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}

func projectID(c *gin.Context) string {
	pctx, _ := project.FromContext(c.Request.Context())
	return pctx.ID
}

func (h *Handler) list(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	list, total, err := h.svc.List(c.Request.Context(), projectID(c), limit, offset)
	if err != nil {
		writeError(c, err)
		return
	}
	if limit > 0 {
		httpx.SetTotalCountHeader(c, limit, total)
	}
	out := make([]Response, 0, len(list))
	for _, r := range list {
		out = append(out, NewResponse(r))
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) get(c *gin.Context) {
	r, err := h.svc.Get(c.Request.Context(), projectID(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewResponse(r))
}

// ActorFrom is the caller ctx carries.
func ActorFrom(ctx context.Context, clientID string) Actor {
	pctx, _ := project.FromContext(ctx)
	actor := Actor{Role: pctx.Role, ClientID: clientID}
	if identity, ok := security.IdentityFromContext(ctx); ok && identity != nil {
		actor.ID = identity.ID
	}
	return actor
}

func (h *Handler) act(do func(context.Context, Actor, string, string) (*Request, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		r, err := do(ctx, ActorFrom(ctx, ""), projectID(c), c.Param("id"))
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, NewResponse(r))
	}
}
