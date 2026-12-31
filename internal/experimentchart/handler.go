package experimentchart

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

const noCharts = "nobody arranged the charts of this experiment"

// Handler serves the charts of experiments.
type Handler struct{ charts *Service }

// NewHandler creates a Handler.
func NewHandler(charts *Service) *Handler { return &Handler{charts: charts} }

// RegisterRoutes mounts /experiment-charts/{experiment}. The name may hold a slash.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/experiment-charts/*experiment", h.get)
	routes.Member.PUT("/experiment-charts/*experiment", h.save)
	routes.Member.DELETE("/experiment-charts/*experiment", h.reset)
}

func target(c *gin.Context) (projectID, experiment string) {
	pctx, _ := project.FromContext(c.Request.Context())
	return pctx.ID, strings.TrimPrefix(c.Param("experiment"), "/")
}

func (h *Handler) get(c *gin.Context) {
	projectID, experiment := target(c)
	charts, err := h.charts.Get(c.Request.Context(), projectID, experiment)
	if httpx.LookupFailed(c, err, charts != nil, noCharts) {
		return
	}
	c.JSON(http.StatusOK, charts)
}

func (h *Handler) save(c *gin.Context) {
	projectID, experiment := target(c)
	var req SaveRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	by := ""
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		by = identity.ID
	}
	charts, err := h.charts.Save(c.Request.Context(), projectID, experiment, req, by)
	switch {
	case errors.Is(err, ErrInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrChanged):
		httpx.Error(c, http.StatusConflict, err.Error())
	case err != nil:
		httpx.InternalError(c, err)
	default:
		c.JSON(http.StatusOK, charts)
	}
}

func (h *Handler) reset(c *gin.Context) {
	projectID, experiment := target(c)
	deleted, err := h.charts.Reset(c.Request.Context(), projectID, experiment)
	if httpx.LookupFailed(c, err, deleted, noCharts) {
		return
	}
	c.Status(http.StatusNoContent)
}
