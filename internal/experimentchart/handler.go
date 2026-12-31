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

const noPage = "nobody put anything on the page of this experiment"

// Handler serves the pages of experiments.
type Handler struct{ charts *Service }

// NewHandler creates a Handler.
func NewHandler(charts *Service) *Handler { return &Handler{charts: charts} }

// RegisterRoutes mounts /experiment-charts/{experiment}. The name may hold a slash.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/experiment-charts/*experiment", h.get)
	routes.Member.PUT("/experiment-charts/*experiment", h.save)
}

func target(c *gin.Context) (projectID, experiment string) {
	pctx, _ := project.FromContext(c.Request.Context())
	return pctx.ID, strings.TrimPrefix(c.Param("experiment"), "/")
}

func (h *Handler) get(c *gin.Context) {
	projectID, experiment := target(c)
	charts, err := h.charts.Get(c.Request.Context(), projectID, experiment)
	if httpx.LookupFailed(c, err, charts != nil, noPage) {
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
