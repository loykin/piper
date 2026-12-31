package alerting

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

type Handler struct{ service *Service }

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/alert-rules", h.list)
	routes.Viewer.GET("/alert-rules/:id", h.get)
	routes.Member.POST("/alert-rules", h.create)
	routes.Member.PATCH("/alert-rules/:id", h.patch)
	routes.Member.DELETE("/alert-rules/:id", h.delete)
}

func (h *Handler) list(c *gin.Context) {
	p, _ := project.FromContext(c.Request.Context())
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.service.List(c.Request.Context(), p.ID, q)
	httpx.WriteList(c, page, err, NewRuleResponses)
}

func (h *Handler) get(c *gin.Context) {
	p, _ := project.FromContext(c.Request.Context())
	rule, err := h.service.Get(c.Request.Context(), p.ID, c.Param("id"))
	if err != nil {
		h.respond(c, err)
		return
	}
	if rule == nil {
		h.respond(c, ErrNotFound)
		return
	}
	c.JSON(http.StatusOK, NewRuleResponse(rule))
}

func (h *Handler) create(c *gin.Context) {
	p, _ := project.FromContext(c.Request.Context())
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	actor := ""
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok {
		actor = identity.ID
	}
	rule, err := h.service.Create(c.Request.Context(), p.ID, actor, req)
	if err != nil {
		h.respond(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewRuleResponse(rule))
}

func (h *Handler) patch(c *gin.Context) {
	p, _ := project.FromContext(c.Request.Context())
	var req PatchRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	rule, err := h.service.Patch(c.Request.Context(), p.ID, c.Param("id"), req)
	if err != nil {
		h.respond(c, err)
		return
	}
	c.JSON(http.StatusOK, NewRuleResponse(rule))
}

func (h *Handler) delete(c *gin.Context) {
	p, _ := project.FromContext(c.Request.Context())
	if err := h.service.Delete(c.Request.Context(), p.ID, c.Param("id")); err != nil {
		h.respond(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) respond(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrAlreadyExists):
		httpx.Error(c, http.StatusConflict, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}
