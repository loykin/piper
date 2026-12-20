package viewer

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/loykin/piper/internal/httpx"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/tunnelproxy"
)

type Handler struct {
	mgr  *Manager
	repo Repository
}

func NewHandler(mgr *Manager, repo Repository) *Handler {
	return &Handler{mgr: mgr, repo: repo}
}

// RegisterRoutes mounts JSON API routes (under /api/projects/:project_id).
// Opening and reading a viewer is viewer-level; stopping one is member.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/runs/:id/artifacts/:step/:artifact/view", h.openViewer)
	rg.GET("/viewers", h.listViewers)
	rg.GET("/viewers/:id", h.getViewer)
	rg.POST("/viewers/:id/stop", project.RequireRole(security.ProjectRoleMember), h.stopViewer)
}

// RegisterProxyRoutes mounts the browser-facing proxy (outside /api/).
func (h *Handler) RegisterProxyRoutes(rg *gin.RouterGroup) {
	rg.Any("/viewers/:id/proxy/*path", h.proxyViewer)
}

func (h *Handler) openViewer(c *gin.Context) {
	projectID := pid(c)
	runID := c.Param("id")
	stepName := c.Param("step")
	artifact := strings.TrimPrefix(c.Param("artifact"), "/")

	var req OpenRequest
	if !httpx.BindJSON(c, &req) {
		return
	}

	v, created, err := h.mgr.Open(c.Request.Context(), projectID, runID, stepName, artifact, req.Type)
	if err != nil {
		switch {
		case errors.Is(err, ErrRunNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		case errors.Is(err, ErrInvalidArtifactRef) || strings.Contains(err.Error(), "unsupported viewer type"):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, NewResponse(projectID, v))
}

func (h *Handler) listViewers(c *gin.Context) {
	viewers, err := h.repo.List(c.Request.Context(), pid(c))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	out := make([]Response, 0, len(viewers))
	for _, v := range viewers {
		out = append(out, NewResponse(pid(c), v))
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) getViewer(c *gin.Context) {
	v, err := h.repo.Get(c.Request.Context(), pid(c), c.Param("id"))
	if httpx.LookupFailed(c, err, v != nil, "viewer not found") {
		return
	}
	c.JSON(http.StatusOK, NewResponse(pid(c), v))
}

func (h *Handler) stopViewer(c *gin.Context) {
	if v, err := h.repo.Get(c.Request.Context(), pid(c), c.Param("id")); httpx.LookupFailed(c, err, v != nil, "viewer not found") {
		return
	}
	if err := h.mgr.Stop(c.Request.Context(), pid(c), c.Param("id")); err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) proxyViewer(c *gin.Context) {
	v, err := h.repo.Get(c.Request.Context(), pid(c), c.Param("id"))
	if httpx.LookupFailed(c, err, v != nil && v.Status == StatusRunning, "viewer not found or not running") {
		return
	}

	if v.Endpoint != "" {
		// Process-based viewer (e.g. TensorBoard): reverse proxy to process.
		target, err := url.Parse(v.Endpoint)
		if err != nil {
			httpx.InternalError(c, err, "invalid endpoint")
			return
		}
		proxyPrefix := v.ProxyURL(pid(c))
		tunnelproxy.ServeReverseProxy(c.Writer, c.Request, target, tunnelproxy.PolicyFunc{
			OnRequest: func(r *http.Request) error {
				// Strip the Piper proxy prefix so upstream sees a clean path.
				r.URL.Path = "/" + strings.TrimPrefix(r.URL.Path, proxyPrefix)
				return nil
			},
		})
		return
	}

	// File-based viewer (e.g. HTML): serve from WorkDir.
	if v.WorkDir == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "viewer has no content"})
		return
	}
	subPath := filepath.FromSlash(strings.TrimPrefix(c.Param("path"), "/"))
	if subPath == "" {
		// Redirect bare root to index.html; prevents http.ServeFile directory listing.
		http.Redirect(c.Writer, c.Request, c.Request.URL.Path+"index.html", http.StatusFound)
		return
	}
	absWorkDir, err := filepath.Abs(v.WorkDir)
	if err != nil {
		httpx.InternalError(c, err, "invalid viewer workdir")
		return
	}
	absPath, err := filepath.Abs(filepath.Join(absWorkDir, subPath))
	if err != nil || !(strings.HasPrefix(absPath, absWorkDir+string(os.PathSeparator)) || absPath == absWorkDir) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid path"})
		return
	}
	info, statErr := os.Stat(absPath)
	if statErr == nil && info.IsDir() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid path"})
		return
	}
	http.ServeFile(c.Writer, c.Request, absPath)
}

func pid(c *gin.Context) string {
	ctx, _ := project.FromContext(c.Request.Context())
	return ctx.ID
}
