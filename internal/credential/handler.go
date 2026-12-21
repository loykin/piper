package credential

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

type Handler struct {
	store *Store
}

func NewHandler(store *Store) *Handler {
	return &Handler{store: store}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/credentials", h.list)
	rg.GET("/credentials/:name", h.get)

	member := rg.Group("", project.RequireRole(security.ProjectRoleMember))
	member.POST("/credentials", h.create)
	member.PATCH("/credentials/:name", h.patch)
	member.POST("/credentials/:name/rotate", h.rotate)
	member.POST("/credentials/:name/test", h.test)
	member.DELETE("/credentials/:name", h.delete)
}

func (h *Handler) list(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	limit, offset := httpx.ParseLimitOffset(c)
	items, err := h.store.List(c.Request.Context(), projectContext.ID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.store.Count(c.Request.Context(), projectContext.ID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, NewResponses(items))
}

func (h *Handler) get(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	item, err := h.store.Get(c.Request.Context(), projectContext.ID, c.Param("name"))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if item == nil {
		httpx.Error(c, http.StatusNotFound, "credential not found")
		return
	}
	c.JSON(http.StatusOK, NewResponse(item))
}

func (h *Handler) create(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	item, err := h.store.Create(c.Request.Context(), projectContext.ID, req)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewResponse(item))
}

func (h *Handler) rotate(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	var req RotateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.store.Rotate(c.Request.Context(), projectContext.ID, c.Param("name"), req); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) patch(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		httpx.Error(c, http.StatusBadRequest, "credential name is required")
		return
	}
	var req PatchRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	item, err := h.store.Patch(c.Request.Context(), projectContext.ID, name, req)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewResponse(item))
}

func (h *Handler) test(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	name := strings.TrimSpace(c.Param("name"))
	var req TestRequest
	if c.Request.ContentLength != 0 {
		if !httpx.BindJSON(c, &req) {
			return
		}
	}
	result, err := h.store.Test(c.Request.Context(), projectContext.ID, name, req)
	if err != nil {
		respondError(c, err)
		return
	}
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadGateway
	}
	c.JSON(status, result)
}

func (h *Handler) delete(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		httpx.Error(c, http.StatusBadRequest, "credential name is required")
		return
	}
	if err := h.store.Delete(c.Request.Context(), projectContext.ID, name); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrAlreadyExists):
		httpx.Error(c, http.StatusConflict, err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrDisabled):
		httpx.Error(c, http.StatusConflict, err.Error())
	case errors.Is(err, ErrInUse):
		httpx.Error(c, http.StatusConflict, err.Error())
	case errors.Is(err, ErrInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrScopeViolation):
		httpx.Error(c, http.StatusForbidden, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}
