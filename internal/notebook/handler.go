package notebook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/statsapi"
	"github.com/loykin/piper/internal/tunnelproxy"
	"github.com/loykin/piper/internal/workloadlog"
)

type HandlerDeps struct {
	Notebooks        Repository
	Volumes          VolumeRepository
	Workspace        WorkspaceReader
	Create           func(ctx context.Context, projectID string, spec Notebook, yamlStr string) (*NotebookServer, error)
	CreateWithVolume func(ctx context.Context, projectID string, spec Notebook, volumeID, yamlStr string) (*NotebookServer, error)
	Stop             func(ctx context.Context, projectID, name string) error
	Restart          func(ctx context.Context, projectID, name string) error
	Delete           func(ctx context.Context, projectID, name string) error
	PurgeVolume      func(ctx context.Context, projectID, volumeID string) error
	// Logs reads the log of a notebook server, as workloadlog.Read does.
	Logs func(ctx context.Context, nb *NotebookServer, cursor string, follow bool, emit func(workloadlog.Line) error) error
}

// Handler is the Gin HTTP handler for the /notebooks domain.
type Handler struct {
	deps HandlerDeps
}

// NewHandler creates a Handler with the given dependencies.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{deps: deps}
}

func currentProjectID(c *gin.Context) string {
	projectContext, _ := project.FromContext(c.Request.Context())
	return projectContext.ID
}

// RegisterRoutes mounts the JSON API routes for notebooks.
// The browser proxy route is registered separately via RegisterProxyRoutes.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/notebooks", h.listNotebooks)
	routes.Viewer.GET("/notebooks/history", h.listNotebookHistory)
	routes.Viewer.GET("/notebooks/:name", h.getNotebook)

	routes.Member.POST("/notebooks", h.createNotebook)
	routes.Member.POST("/notebooks/:name/stop", h.stopNotebook)
	routes.Member.POST("/notebooks/:name/start", h.startNotebook)
	routes.Member.DELETE("/notebooks/:name", h.deleteNotebook)
	// Like the proxy: what the server prints is its users' work.
	routes.Member.GET("/notebooks/:name/logs", h.getLogs)
	routes.Member.GET("/notebooks/:name/logs/stream", h.streamLogs)

	if h.deps.Volumes != nil {
		routes.Viewer.GET("/notebook-volumes", h.listVolumes)
		routes.Viewer.GET("/notebook-volumes/:id/files", h.listVolumeFiles)
		routes.Viewer.GET("/notebook-volumes/:id/notebook-cells", h.listNotebookCells)
		routes.Member.DELETE("/notebook-volumes/:id", h.purgeVolume)
	}
}

// RegisterProxyRoutes mounts the browser proxy at the given router group.
// Must be called on a group that already has :project_id in its path so
// proxyNotebook can build the correct Jupyter base_url and redirect prefix.
//
// Expected group path: /projects/:project_id
//
// The proxy requires ProjectRoleMember: JupyterLab runs arbitrary code
// (kernels, terminals) as the notebook server's user, which is operating a
// workload, not inspecting one. The mounting group only guarantees Viewer.
func (h *Handler) RegisterProxyRoutes(rg *gin.RouterGroup) {
	rg.Any("/notebooks/:name/proxy/*path", project.RequireRole(security.ProjectRoleMember), h.proxyNotebook)
}

// GET /notebooks
func (h *Handler) listNotebooks(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	projectID := currentProjectID(c)
	nbs, err := h.deps.Notebooks.List(c.Request.Context(), projectID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.deps.Notebooks.Count(c.Request.Context(), projectID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, NewNotebookServerResponses(nbs))
}

// POST /notebooks — body: {"yaml": "...", "volume_id": "optional-uuid"}
// Returns 201 Created immediately with status=provisioning (or starting when reusing a volume).
// Actual server startup happens asynchronously; poll GET /notebooks/:name for status updates.
func (h *Handler) createNotebook(c *gin.Context) {
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.YAML == "" {
		httpx.Error(c, http.StatusBadRequest, "yaml field is required")
		return
	}

	spec, err := Parse([]byte(req.YAML))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid YAML: "+err.Error())
		return
	}

	var nb *NotebookServer
	if req.VolumeID != "" {
		if h.deps.CreateWithVolume == nil {
			httpx.Error(c, http.StatusInternalServerError, "CreateWithVolume not configured")
			return
		}
		nb, err = h.deps.CreateWithVolume(c.Request.Context(), currentProjectID(c), *spec, req.VolumeID, req.YAML)
	} else {
		if h.deps.Create == nil {
			httpx.Error(c, http.StatusInternalServerError, "Create not configured")
			return
		}
		nb, err = h.deps.Create(c.Request.Context(), currentProjectID(c), *spec, req.YAML)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, ErrConflict) {
			status = http.StatusConflict
		}
		httpx.Error(c, status, err.Error())
		return
	}
	c.JSON(http.StatusCreated, NewNotebookServerResponse(nb))
}

// GET /notebooks/history
func (h *Handler) listNotebookHistory(c *gin.Context) {
	filter := history.FilterFromRequest(c)
	projectID := currentProjectID(c)
	records, err := h.deps.Notebooks.ListHistory(c.Request.Context(), projectID, filter)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if filter.Limit > 0 {
		total, err := h.deps.Notebooks.CountHistory(c.Request.Context(), projectID, filter)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, filter.Limit, total)
	}
	c.JSON(http.StatusOK, NewNotebookHistoryResponses(records))
}

// GET /notebooks/:name
func (h *Handler) getNotebook(c *gin.Context) {
	name := c.Param("name")
	nb, err := h.deps.Notebooks.Get(c.Request.Context(), currentProjectID(c), name)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if nb == nil {
		httpx.Error(c, http.StatusNotFound, "notebook not found")
		return
	}
	c.JSON(http.StatusOK, NewNotebookServerResponse(nb))
}

// notebookLog is the log of nb.
func (h *Handler) notebookLog(nb *NotebookServer) workloadlog.Read {
	return func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
		return h.deps.Logs(ctx, nb, cursor, follow, emit)
	}
}

// GET /notebooks/:name/logs
func (h *Handler) getLogs(c *gin.Context) {
	nb, err := h.deps.Notebooks.Get(c.Request.Context(), currentProjectID(c), c.Param("name"))
	if httpx.LookupFailed(c, err, nb != nil, "notebook not found") {
		return
	}
	statsapi.ServeWorkloadLog(c, h.notebookLog(nb))
}

// GET /notebooks/:name/logs/stream  — SSE, ends when the notebook has stopped,
// failed or been deleted
func (h *Handler) streamLogs(c *gin.Context) {
	projectID, name := currentProjectID(c), c.Param("name")
	nb, err := h.deps.Notebooks.Get(c.Request.Context(), projectID, name)
	if httpx.LookupFailed(c, err, nb != nil, "notebook not found") {
		return
	}
	statsapi.StreamWorkloadLog(c, func(ctx context.Context) statsapi.WorkloadState {
		nb, err := h.deps.Notebooks.Get(ctx, projectID, name)
		if err != nil {
			return statsapi.WorkloadState{} // ask again
		}
		if nb == nil {
			return statsapi.WorkloadState{Status: StatusStopped, Ended: true}
		}
		return statsapi.WorkloadState{
			Read:   h.notebookLog(nb),
			Status: nb.Status,
			Ended:  nb.Status == StatusStopped || nb.Status == StatusFailed,
		}
	})
}

// POST /notebooks/:name/stop — halts the process, preserves record and work dir.
func (h *Handler) stopNotebook(c *gin.Context) {
	name := c.Param("name")
	if h.deps.Stop == nil {
		httpx.Error(c, http.StatusInternalServerError, "Stop not configured")
		return
	}
	if err := h.deps.Stop(c.Request.Context(), currentProjectID(c), name); err != nil {
		writeLifecycleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// POST /notebooks/:name/start — restarts a stopped notebook using its existing work dir.
func (h *Handler) startNotebook(c *gin.Context) {
	name := c.Param("name")
	if h.deps.Restart == nil {
		httpx.Error(c, http.StatusInternalServerError, "Restart not configured")
		return
	}
	if err := h.deps.Restart(c.Request.Context(), currentProjectID(c), name); err != nil {
		writeLifecycleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// DELETE /notebooks/:name — removes the server record and releases the backing volume.
// The volume's work directory is preserved on disk (recoverable via the volume endpoint).
func (h *Handler) deleteNotebook(c *gin.Context) {
	name := c.Param("name")
	if h.deps.Delete == nil {
		httpx.Error(c, http.StatusInternalServerError, "Delete not configured")
		return
	}
	if err := h.deps.Delete(c.Request.Context(), currentProjectID(c), name); err != nil {
		writeLifecycleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func writeLifecycleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrConflict):
		httpx.Error(c, http.StatusConflict, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}

// GET /notebook-volumes — list all volumes for the current project.
func (h *Handler) listVolumes(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	projectID := currentProjectID(c)
	vols, err := h.deps.Volumes.List(c.Request.Context(), projectID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.deps.Volumes.Count(c.Request.Context(), projectID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, NewNotebookVolumeResponses(vols))
}

// GET /notebook-volumes/:id/files — list files inside the volume's workspace.
// Query params: ext (comma-separated extensions), path (subpath within volume).
// WorkspaceReader abstracts the runtime boundary: baremetal/docker read the
// host directory, while K8s execs into the currently-running notebook pod.
func (h *Handler) listVolumeFiles(c *gin.Context) {
	id := c.Param("id")
	vol, err := h.deps.Volumes.Get(c.Request.Context(), currentProjectID(c), id)
	if httpx.LookupFailed(c, err, vol != nil, "volume not found") {
		return
	}
	extFilter := c.Query("ext")
	extAllowed := map[string]bool{}
	if extFilter != "" {
		for _, e := range strings.Split(extFilter, ",") {
			if e = strings.TrimSpace(e); e != "" {
				extAllowed[e] = true
			}
		}
	}

	subPath, err := CleanWorkspacePath(c.Query("path"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid path")
		return
	}
	workspaceFiles, err := h.deps.Workspace.ListFiles(c.Request.Context(), vol, subPath)
	if err != nil {
		h.writeFilesResponse(c, UnavailableResponse(err.Error()))
		return
	}

	files := make([]string, 0, min(len(workspaceFiles), 500))
	truncated := false
	for _, wf := range workspaceFiles {
		rel, cleanErr := CleanWorkspacePath(wf.Rel)
		if cleanErr != nil || rel == "" || workspacePathHidden(rel) {
			continue
		}
		if len(extAllowed) > 0 && !extAllowed[path.Ext(rel)] {
			continue
		}
		if subPath != "" {
			rel = subPath + "/" + rel
		}
		files = append(files, rel)
		if len(files) == 500 {
			truncated = true
			break
		}
	}
	sort.Strings(files)
	h.writeFilesResponse(c, ReadyResponse(files, truncated))
}

// GET /notebook-volumes/:id/notebook-cells — the source of the code cells of the
// notebook at path that carry tag. Outputs and other cells are not returned.
func (h *Handler) listNotebookCells(c *gin.Context) {
	ctx := c.Request.Context()
	vol, err := h.deps.Volumes.Get(ctx, currentProjectID(c), c.Param("id"))
	if httpx.LookupFailed(c, err, vol != nil, "volume not found") {
		return
	}
	rel, err := CleanWorkspacePath(c.Query("path"))
	if err != nil || path.Ext(rel) != ".ipynb" || workspacePathHidden(rel) {
		httpx.Error(c, http.StatusBadRequest, "path must name a .ipynb file in the volume")
		return
	}
	tag := c.Query("tag")
	if tag == "" {
		httpx.Error(c, http.StatusBadRequest, "tag is required")
		return
	}
	isDir, size, err := h.deps.Workspace.Stat(ctx, vol, rel)
	if errors.Is(err, fs.ErrNotExist) || err == nil && isDir {
		httpx.Error(c, http.StatusNotFound, "notebook not found in the volume")
		return
	}
	if err != nil {
		c.JSON(http.StatusConflict, httpx.ErrorResponse{Error: err.Error(), Code: "volume_unavailable"})
		return
	}
	if size > maxNotebookBytes {
		httpx.Error(c, http.StatusRequestEntityTooLarge, "the notebook is larger than 32 MiB; clear its outputs")
		return
	}
	file, err := h.deps.Workspace.Open(ctx, vol, rel)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, maxNotebookBytes))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	doc, err := jupyter.ParseNotebook(raw)
	if err != nil {
		httpx.Error(c, http.StatusUnprocessableEntity, "the file is not a notebook Piper can read")
		return
	}
	cells := []NotebookCellResponse{}
	for _, cell := range doc.Cells {
		var tags []string
		_ = json.Unmarshal(cell.Metadata["tags"], &tags)
		if cell.CellType == "code" && slices.Contains(tags, tag) {
			cells = append(cells, NotebookCellResponse{Source: cell.Source.String()})
		}
	}
	c.JSON(http.StatusOK, cells)
}

const maxNotebookBytes = 32 << 20

// NotebookCellResponse is one item of GET /notebook-volumes/{id}/notebook-cells.
type NotebookCellResponse struct {
	Source string `json:"source"`
}

func workspacePathHidden(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func (h *Handler) writeFilesResponse(c *gin.Context, resp *FSListFilesResponse) {
	c.Header("X-Piper-Files-Truncated", strconv.FormatBool(resp.Truncated))

	switch resp.State {
	case FSAccessUnavailable:
		c.JSON(http.StatusConflict, httpx.ErrorResponse{Error: resp.Message, Code: "volume_unavailable"})
	default:
		files := resp.Files
		if files == nil {
			files = []string{}
		}
		c.JSON(http.StatusOK, files)
	}
}

// DELETE /notebook-volumes/:id — permanently delete a released volume.
func (h *Handler) purgeVolume(c *gin.Context) {
	id := c.Param("id")
	vol, err := h.deps.Volumes.Get(c.Request.Context(), currentProjectID(c), id)
	if httpx.LookupFailed(c, err, vol != nil, "volume not found") {
		return
	}
	if h.deps.PurgeVolume == nil {
		httpx.Error(c, http.StatusInternalServerError, "PurgeVolume not configured")
		return
	}
	if err := h.deps.PurgeVolume(c.Request.Context(), currentProjectID(c), id); err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}

// ANY /notebooks/:name/proxy/*path — reverse-proxies to the notebook endpoint.
// Handles both HTTP and WebSocket (required for Jupyter kernel communication).
// Called from a group that has :project_id in scope, so the full Jupyter
// base_url is /projects/:project_id/notebooks/:name/proxy. Endpoint is
// always a plain, directly reachable URL — every direct-runtime driver
// (docker/baremetal/k8s) returns one, since Piper dispatches in-process now
// and there is no more agent tunnel to relay through.
func (h *Handler) proxyNotebook(c *gin.Context) {
	projectID := currentProjectID(c)
	name := c.Param("name")
	nb, err := h.deps.Notebooks.Get(c.Request.Context(), projectID, name)
	if httpx.LookupFailed(c, err, nb != nil, "notebook not found") {
		return
	}
	if nb.Status != StatusRunning || nb.Endpoint == "" {
		httpx.Error(c, http.StatusServiceUnavailable, "notebook is not running")
		return
	}

	target, err := url.Parse(nb.Endpoint)
	if err != nil {
		httpx.InternalError(c, err, "invalid notebook endpoint")
		return
	}

	proxyPrefix := "/projects/" + projectID + "/notebooks/" + name + "/proxy"
	upstreamPath := tunnelproxy.JoinPathPrefix(proxyPrefix, c.Param("path"))

	policy, err := tunnelproxy.BuildPolicy("notebook", tunnelproxy.PolicyContext{
		Request:     c.Request,
		Name:        name,
		Token:       nb.Token,
		Host:        c.Request.Host,
		Scheme:      tunnelproxy.RequestScheme(c.Request),
		ProxyPrefix: proxyPrefix,
	})
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	// The upstream request follows the client's: it ends when the client
	// goes away, also when the request was relayed to a remote Member,
	// whose stream writer has no CloseNotify to watch instead.
	r2 := c.Request.Clone(c.Request.Context())
	r2.URL.Path = upstreamPath
	r2.URL.RawPath = ""
	tunnelproxy.ServeReverseProxy(c.Writer, r2, target, policy)
}
