package experimentchart

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// Response is the API shape of an experiment's arranged charts.
type Response struct {
	Charts    []Chart   `json:"charts"`
	Revision  string    `json:"revision"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SaveRequest replaces the charts. Revision is that of the charts the caller
// started from, empty when there were none.
type SaveRequest struct {
	Charts   []Chart `json:"charts" binding:"required"`
	Revision string  `json:"revision"`
}

const noCharts = "nobody arranged the charts of this experiment"

// Handler serves the charts of experiments.
type Handler struct{ repo Repository }

// NewHandler creates a Handler.
func NewHandler(repo Repository) *Handler { return &Handler{repo: repo} }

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

func respond(c *gin.Context, b *Board) {
	charts := []Chart{}
	if err := json.Unmarshal([]byte(b.ChartsJSON), &charts); err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, Response{Charts: charts, Revision: b.Revision, UpdatedBy: b.UpdatedBy, UpdatedAt: b.UpdatedAt})
}

func (h *Handler) get(c *gin.Context) {
	projectID, experiment := target(c)
	b, err := h.repo.Get(c.Request.Context(), projectID, experiment)
	if httpx.LookupFailed(c, err, b != nil, noCharts) {
		return
	}
	respond(c, b)
}

func (h *Handler) save(c *gin.Context) {
	projectID, experiment := target(c)
	var req SaveRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := check(experiment, req.Charts); err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	charts, err := json.Marshal(req.Charts)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	b := &Board{ProjectID: projectID, Experiment: experiment, ChartsJSON: string(charts), Revision: uuid.NewString(), UpdatedAt: time.Now().UTC()}
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		b.UpdatedBy = identity.ID
	}
	saved, err := h.repo.Save(c.Request.Context(), req.Revision, b)
	if err == nil && !saved {
		err = ErrChanged
	}
	switch {
	case errors.Is(err, ErrChanged):
		httpx.Error(c, http.StatusConflict, err.Error())
	case err != nil:
		httpx.InternalError(c, err)
	default:
		respond(c, b)
	}
}

func (h *Handler) reset(c *gin.Context) {
	projectID, experiment := target(c)
	deleted, err := h.repo.Delete(c.Request.Context(), projectID, experiment)
	if httpx.LookupFailed(c, err, deleted, noCharts) {
		return
	}
	c.Status(http.StatusNoContent)
}
