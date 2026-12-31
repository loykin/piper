package execplane

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/storage"
)

// registerFileRoutes mounts the project's file browser
// (docs/design/project-files.md): the store under the project's prefix, as it
// is. It knows nothing of what a folder is for. A path is relative to the
// project.
func (p *App) registerFileRoutes(routes project.RoleRoutes) {
	routes.Admin.GET("/files", p.listFiles)
	routes.Admin.GET("/files/*path", p.downloadFile)
	routes.Admin.PUT("/files/*path", p.putFile)
	routes.Admin.DELETE("/files/*path", p.deleteFile)
}

// FileEntry is one row of a folder. Only a file has a size and a time: a
// store keeps none for a folder, and adding them up reads every file in it.
type FileEntry struct {
	// Path is relative to the project; a folder's ends in "/".
	Path       string    `json:"path"`
	IsDir      bool      `json:"is_dir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at,omitzero"`
}

// GET /files?prefix= lists one level of what starts with
// prefix: "runs/" is a folder, "runs/iris-" what in it begins with iris-.
func (p *App) listFiles(c *gin.Context) {
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	projectID := currentProject(c)
	root := objectkey.Project(projectID)
	key := root
	if prefix := c.Query("prefix"); prefix != "" {
		var err error
		if key, err = objectkey.File(projectID, prefix); err != nil {
			httpx.Error(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	objs, err := p.store.List(ctx, key, "/")
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	entries := make([]FileEntry, 0, len(objs))
	for _, obj := range objs {
		entries = append(entries, FileEntry{Path: strings.TrimPrefix(obj.Key, root), IsDir: obj.IsDir, Size: obj.Size, ModifiedAt: obj.ModifiedAt})
	}
	// By name, folders first.
	slices.SortFunc(entries, func(a, b FileEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})

	// A folder comes before a file whatever the order, as in a file manager.
	page, err := listing.Slice(entries, q, func(f FileEntry) string { return path.Base(f.Path) }, nil)
	httpx.WriteList(c, page, err, func(items []FileEntry) []FileEntry { return items })
}

// fileKey is the key of the path in the URL; it answers 400 and "" for one
// that is not valid.
func fileKey(c *gin.Context) string {
	key, err := objectkey.File(currentProject(c), strings.TrimPrefix(c.Param("path"), "/"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return ""
	}
	return key
}

// GET /files/*path
func (p *App) downloadFile(c *gin.Context) {
	if key := fileKey(c); key != "" {
		p.downloadStored(c, key)
	}
}

// downloadStored streams the object key as an attachment, or answers 404.
func (p *App) downloadStored(c *gin.Context, key string) {
	rc, err := p.store.Get(c.Request.Context(), key)
	if errors.Is(err, storage.ErrNotFound) {
		httpx.Error(c, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	defer func() { _ = rc.Close() }()
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(key)}))
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)
}

// PUT /files/*path stores the body as the file, replacing one of that name.
func (p *App) putFile(c *gin.Context) {
	key := fileKey(c)
	if key == "" {
		return
	}
	if strings.HasSuffix(key, "/") {
		httpx.Error(c, http.StatusBadRequest, "a file's path does not end in /")
		return
	}
	if err := putUploadFile(c.Request.Context(), p.store, key, c.Request.Body); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Error(c, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		httpx.InternalError(c, err, "store file")
		return
	}
	c.Status(http.StatusNoContent)
}

// DELETE /files/*path deletes a file, or a folder with everything in it.
func (p *App) deleteFile(c *gin.Context) {
	key := fileKey(c)
	if key == "" {
		return
	}
	found, err := deleteStored(c.Request.Context(), p.store, p.cfg.OutputDir, key)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if !found {
		httpx.Error(c, http.StatusNotFound, "file not found")
		return
	}
	c.Status(http.StatusNoContent)
}
