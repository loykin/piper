package serving

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
)

// HandlerDeps holds all dependencies required by the serving handler.
type HandlerDeps struct {
	Services Repository
	Deploy   func(ctx context.Context, projectID string, yaml []byte) (*Service, error)
	Stop     func(ctx context.Context, projectID, name string) error
	Restart  func(ctx context.Context, projectID, name string) error
	Delete   func(ctx context.Context, projectID, name string) error
	Proxy    http.Handler
}

// Handler is the Gin HTTP handler for the /services domain.
type Handler struct {
	deps HandlerDeps
}

// NewHandler creates a new serving Handler with the given dependencies.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{deps: deps}
}

func currentProjectID(c *gin.Context) string {
	projectContext, _ := project.FromContext(c.Request.Context())
	return projectContext.ID
}

// RegisterRoutes mounts the JSON API routes for serving.
// The browser predict proxy is registered separately via RegisterProxyRoutes.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/services", h.listServices)
	routes.Viewer.GET("/services/history", h.listServiceHistory)
	routes.Viewer.GET("/services/:name", h.getService)

	routes.Member.POST("/services", h.createService)
	routes.Member.DELETE("/services/:name", h.deleteService)
	routes.Member.POST("/services/:name/restart", h.restartService)
}

// RegisterProxyRoutes mounts the browser predict proxy at the given router group.
// Expected group path: /projects/:project_id
func (h *Handler) RegisterProxyRoutes(rg *gin.RouterGroup) {
	if h.deps.Proxy != nil {
		rg.Any("/services/predict/*path", gin.WrapH(h.deps.Proxy))
	}
}

// GET /services
func (h *Handler) listServices(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	projectID := currentProjectID(c)
	svcs, err := h.deps.Services.List(c.Request.Context(), projectID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.deps.Services.Count(c.Request.Context(), projectID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, NewServiceResponses(svcs))
}

// POST /services answers 409 service_exists for a name in use, unless the
// caller asks for the replacement with ?replace=true.
func (h *Handler) createService(c *gin.Context) {
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if h.deps.Deploy == nil {
		httpx.Error(c, http.StatusInternalServerError, "Deploy not configured")
		return
	}
	spec, err := Parse([]byte(req.YAML))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if c.Query("replace") != "true" {
		existing, err := h.deps.Services.Get(c.Request.Context(), currentProjectID(c), spec.Metadata.Name)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		if existing != nil {
			state := existing.Status
			if existing.Status == StatusRunning {
				state += ", " + existing.Endpoint
			}
			c.JSON(http.StatusConflict, httpx.ErrorResponse{
				Error: fmt.Sprintf("service %q already exists (%s); replacing it stops it and records it in the service history", existing.Name, state),
				Code:  "service_exists",
			})
			return
		}
	}
	svc, err := h.deps.Deploy(c.Request.Context(), currentProjectID(c), []byte(req.YAML))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusCreated, NewServiceResponse(svc))
}

// GET /services/history
func (h *Handler) listServiceHistory(c *gin.Context) {
	filter := history.FilterFromRequest(c)
	projectID := currentProjectID(c)
	records, err := h.deps.Services.ListHistory(c.Request.Context(), projectID, filter)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if filter.Limit > 0 {
		total, err := h.deps.Services.CountHistory(c.Request.Context(), projectID, filter)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, filter.Limit, total)
	}
	c.JSON(http.StatusOK, NewServiceHistoryResponses(records))
}

// GET /services/:name
func (h *Handler) getService(c *gin.Context) {
	name := c.Param("name")
	svc, err := h.deps.Services.Get(c.Request.Context(), currentProjectID(c), name)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if svc == nil {
		httpx.Error(c, http.StatusNotFound, "service not found")
		return
	}
	c.JSON(http.StatusOK, NewServiceResponse(svc))
}

// DELETE /services/:name
func (h *Handler) deleteService(c *gin.Context) {
	name := c.Param("name")
	if err := h.deps.Delete(c.Request.Context(), currentProjectID(c), name); err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Error(c, http.StatusNotFound, "service not found")
			return
		}
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// POST /services/:name/restart
func (h *Handler) restartService(c *gin.Context) {
	name := c.Param("name")
	svc, err := h.deps.Services.Get(c.Request.Context(), currentProjectID(c), name)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if svc == nil {
		httpx.Error(c, http.StatusNotFound, "service not found")
		return
	}
	if h.deps.Restart != nil {
		if err := h.deps.Restart(c.Request.Context(), currentProjectID(c), name); err != nil {
			// A model the stored spec names that no longer exists (a deleted
			// upload, an expired artifact) is the caller's to fix: 400 with
			// the resolver's message, and the running version is untouched.
			if errors.Is(err, ErrModelNotFound) {
				httpx.Error(c, http.StatusBadRequest, err.Error())
				return
			}
			httpx.InternalError(c, err)
			return
		}
	}
	c.Status(http.StatusNoContent)
}
