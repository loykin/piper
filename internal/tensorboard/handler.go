package tensorboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/statsapi"
	"github.com/loykin/piper/internal/tunnelproxy"
	"github.com/loykin/piper/internal/workloadlog"
)

// Response is the API shape of a TensorBoard.
type Response struct {
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	RunID     string    `json:"run_id"`
	Artifact  string    `json:"artifact"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason"`
	Endpoint  string    `json:"endpoint"`
	Namespace string    `json:"namespace,omitempty"`
	YAML      string    `json:"yaml,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewResponse returns tb as stored, its YAML included (ADR 0012).
func NewResponse(tb *TensorBoard) Response { return Response(*tb) }

// NewResponses is NewResponse for a list, without the YAML.
func NewResponses(tbs []*TensorBoard) []Response {
	out := make([]Response, 0, len(tbs))
	for _, tb := range tbs {
		row := NewResponse(tb)
		row.YAML = ""
		out = append(out, row)
	}
	return out
}

// CreateRequest is the body of POST /tensorboards.
type CreateRequest struct {
	YAML string `json:"yaml"`
}

// HandlerDeps holds what the handler needs. Start and Restart resolve the logs first.
type HandlerDeps struct {
	Repo    Repository
	Start   func(ctx context.Context, projectID string, yaml []byte) (*TensorBoard, error)
	Restart func(ctx context.Context, tb *TensorBoard) error
	Delete  func(ctx context.Context, projectID, name string) error
	// Logs reads the log of a TensorBoard, as workloadlog.Read does.
	Logs func(ctx context.Context, tb *TensorBoard, cursor string, follow bool, emit func(workloadlog.Line) error) error
}

// Handler is the Gin HTTP handler for /tensorboards.
type Handler struct{ deps HandlerDeps }

func NewHandler(deps HandlerDeps) *Handler { return &Handler{deps: deps} }

// RegisterRoutes mounts the JSON API.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/tensorboards", h.list)
	routes.Viewer.GET("/tensorboards/:name", h.get)
	routes.Viewer.GET("/tensorboards/:name/logs", h.getLogs)
	routes.Viewer.GET("/tensorboards/:name/logs/stream", h.streamLogs)

	routes.Member.POST("/tensorboards", h.create)
	routes.Member.DELETE("/tensorboards/:name", h.delete)
	routes.Member.POST("/tensorboards/:name/restart", h.restart)
}

// RegisterProxyRoutes mounts the browser proxy at the group /projects/:project_id.
func (h *Handler) RegisterProxyRoutes(rg *gin.RouterGroup) {
	rg.Any("/tensorboards/:name/proxy/*path", h.proxy)
}

func currentProjectID(c *gin.Context) string {
	projectContext, _ := project.FromContext(c.Request.Context())
	return projectContext.ID
}

// find answers the request itself, and returns nil, when there is none of that name.
func (h *Handler) find(c *gin.Context) *TensorBoard {
	tb, err := h.deps.Repo.Get(c.Request.Context(), currentProjectID(c), c.Param("name"))
	if httpx.LookupFailed(c, err, tb != nil, "tensorboard not found") {
		return nil
	}
	return tb
}

// GET /tensorboards
func (h *Handler) list(c *gin.Context) {
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.deps.Repo.List(c.Request.Context(), currentProjectID(c), q)
	httpx.WriteList(c, page, err, NewResponses)
}

// POST /tensorboards
func (h *Handler) create(c *gin.Context) {
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	tb, err := h.deps.Start(c.Request.Context(), currentProjectID(c), []byte(req.YAML))
	if errors.Is(err, ErrExists) {
		c.JSON(http.StatusConflict, httpx.ErrorResponse{
			Error: "a TensorBoard of this name already exists; choose another name, or delete that one first",
			Code:  "tensorboard_exists",
		})
		return
	}
	if errors.Is(err, run.ErrDeleted) {
		httpx.Error(c, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusCreated, NewResponse(tb))
}

// GET /tensorboards/:name
func (h *Handler) get(c *gin.Context) {
	if tb := h.find(c); tb != nil {
		c.JSON(http.StatusOK, NewResponse(tb))
	}
}

// DELETE /tensorboards/:name
func (h *Handler) delete(c *gin.Context) {
	err := h.deps.Delete(c.Request.Context(), currentProjectID(c), c.Param("name"))
	if errors.Is(err, folderserver.ErrNotFound) {
		httpx.Error(c, http.StatusNotFound, "tensorboard not found")
		return
	}
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// POST /tensorboards/:name/restart
func (h *Handler) restart(c *gin.Context) {
	tb := h.find(c)
	if tb == nil {
		return
	}
	err := h.deps.Restart(c.Request.Context(), tb)
	if errors.Is(err, artifact.ErrNotFound) {
		// The run or its files are gone: the caller's to fix, and nothing was stopped.
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, run.ErrDeleted) {
		httpx.Error(c, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) log(tb *TensorBoard) workloadlog.Read {
	return func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
		return h.deps.Logs(ctx, tb, cursor, follow, emit)
	}
}

// GET /tensorboards/:name/logs
func (h *Handler) getLogs(c *gin.Context) {
	if tb := h.find(c); tb != nil {
		statsapi.ServeWorkloadLog(c, h.log(tb))
	}
}

// GET /tensorboards/:name/logs/stream — SSE, ends when it has stopped, failed or been deleted
func (h *Handler) streamLogs(c *gin.Context) {
	tb := h.find(c)
	if tb == nil {
		return
	}
	projectID, name := tb.ProjectID, tb.Name
	statsapi.StreamWorkloadLog(c, func(ctx context.Context) statsapi.WorkloadState {
		tb, err := h.deps.Repo.Get(ctx, projectID, name)
		if err != nil {
			return statsapi.WorkloadState{} // ask again
		}
		if tb == nil {
			return statsapi.WorkloadState{Status: StatusStopped, Ended: true}
		}
		return statsapi.WorkloadState{
			Read:   h.log(tb),
			Status: tb.Status,
			Ended:  tb.Status == StatusStopped || tb.Status == StatusFailed,
		}
	})
}

// ANY /tensorboards/:name/proxy/*path — the page itself. The program gets the path
// after the proxy, and links relative to it work.
func (h *Handler) proxy(c *gin.Context) {
	tb := h.find(c)
	if tb == nil {
		return
	}
	if tb.Status != StatusRunning || tb.Endpoint == "" {
		httpx.Error(c, http.StatusServiceUnavailable, "tensorboard is not running")
		return
	}
	target, err := url.Parse(tb.Endpoint)
	if err != nil {
		httpx.InternalError(c, err, "invalid tensorboard endpoint")
		return
	}
	prefix := fmt.Sprintf("/projects/%s/tensorboards/%s/proxy", tb.ProjectID, tb.Name)
	host, scheme := c.Request.Host, tunnelproxy.RequestScheme(c.Request)
	req := c.Request.Clone(c.Request.Context())
	req.URL.Path = c.Param("path")
	req.URL.RawPath = ""
	tunnelproxy.ServeReverseProxy(c.Writer, req, target, tunnelproxy.PolicyFunc{
		OnRequest: func(out *http.Request) error {
			tunnelproxy.SetForwardedHeaders(out, host, scheme)
			return nil
		},
		OnResponse: func(resp *http.Response) error { return tunnelproxy.RewriteLocationPrefix(resp, prefix) },
	})
}
