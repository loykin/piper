package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/storage"
	"github.com/loykin/piper/pkg/upload"
)

// UploadFile is one file of an upload: its path inside the upload folder.
type UploadFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// UploadDetail is an upload row plus its file list.
type UploadDetail struct {
	upload.Upload
	Files []UploadFile `json:"files"`
}

// errUploadNameTaken answers 409. The message tells the user the way out:
// an upload never changes, so a new one needs a new name.
func errUploadNameTaken(name string) error {
	return fmt.Errorf("upload %s already exists; delete it or choose another name", name)
}

// registerUploadRoutes mounts the write-once uploads API
// (docs/design/project-isolation.md §2.1). Home mounts it behind the
// streaming relay, so a remote project's uploads live on the Member that
// owns the project; a remote Member mounts it on its tunnel router. No route
// changes an existing upload.
func (p *App) registerUploadRoutes(projectAPI *gin.RouterGroup) {
	member := projectAPI.Group("", project.RequireRole(security.ProjectRoleMember))
	projectAPI.GET("/uploads", p.listUploads)
	projectAPI.GET("/uploads/:name", p.getUpload)
	projectAPI.GET("/uploads/:name/files/*path", p.downloadUploadFile)
	member.POST("/uploads", p.createUpload)
	member.DELETE("/uploads/:name", p.deleteUpload)
}

func (p *App) requireStore(c *gin.Context) bool {
	if p.store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "artifact store is unavailable"})
		return false
	}
	return true
}

// lookupUpload answers 404 (or 500) and returns nil when the URL's upload
// does not exist in the project.
func (p *App) lookupUpload(c *gin.Context) *upload.Upload {
	u, err := p.repos.Upload.GetByName(c.Request.Context(), currentProject(c), c.Param("name"))
	if httpx.LookupFailed(c, err, u != nil, "upload not found") {
		return nil
	}
	return u
}

func currentProject(c *gin.Context) string {
	projectContext, _ := project.FromContext(c.Request.Context())
	return projectContext.ID
}

// GET /uploads
func (p *App) listUploads(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	ctx := c.Request.Context()
	projectID := currentProject(c)
	list, err := p.repos.Upload.List(ctx, projectID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := p.repos.Upload.Count(ctx, projectID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, list)
}

// GET /uploads/:name
func (p *App) getUpload(c *gin.Context) {
	if !p.requireStore(c) {
		return
	}
	u := p.lookupUpload(c)
	if u == nil {
		return
	}
	prefix := objectkey.Upload(u.ProjectID, u.ID)
	objs, err := p.store.List(c.Request.Context(), prefix, "")
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	files := make([]UploadFile, 0, len(objs))
	for _, obj := range objs {
		files = append(files, UploadFile{Path: strings.TrimPrefix(obj.Key, prefix), Size: obj.Size})
	}
	c.JSON(http.StatusOK, UploadDetail{Upload: *u, Files: files})
}

// GET /uploads/:name/files/*path
func (p *App) downloadUploadFile(c *gin.Context) {
	if !p.requireStore(c) {
		return
	}
	rel, err := objectkey.CleanUploadPath(c.Param("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	u := p.lookupUpload(c)
	if u == nil {
		return
	}
	rc, err := p.store.Get(c.Request.Context(), objectkey.Upload(u.ProjectID, u.ID)+rel)
	if errors.Is(err, storage.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "file not found"})
		return
	}
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	defer func() { _ = rc.Close() }()
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)}))
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)
}

// DELETE /uploads/:name removes the row, then the files under its id. The
// row is the only "this upload exists" fact, so once it is gone nothing
// reads the files; a failure to delete them is logged, and project delete
// removes them with the project prefix.
func (p *App) deleteUpload(c *gin.Context) {
	if !p.requireStore(c) {
		return
	}
	u := p.lookupUpload(c)
	if u == nil {
		return
	}
	ctx := c.Request.Context()
	if err := p.repos.Upload.Delete(ctx, u.ProjectID, u.ID); err != nil {
		httpx.InternalError(c, err)
		return
	}
	if err := deletePrefix(ctx, p.store, objectkey.Upload(u.ProjectID, u.ID)); err != nil {
		slog.Warn("delete upload files failed", "project_id", u.ProjectID, "upload", u.Name, "upload_id", u.ID, "err", err)
	}
	c.Status(http.StatusNoContent)
}

func deletePrefix(ctx context.Context, store storage.Store, prefix string) error {
	objs, err := store.List(ctx, prefix, "")
	if err != nil || len(objs) == 0 {
		return err
	}
	keys := make([]string, len(objs))
	for i, obj := range objs {
		keys[i] = obj.Key
	}
	return store.Delete(ctx, keys...)
}

// POST /uploads (multipart): a "name" field, then one or more "files"
// parts whose filename is the file's path inside the upload.
//
// Order: a taken name answers 409 before anything is written. Otherwise the
// server picks a fresh id, writes every file under objectkey.Upload(p, id)
// and inserts the row last; a name lost to a concurrent upload at insert is
// the same 409. Files of a failed request stay under an id with no row
// (recorded limitation): nothing reads them, and project delete removes them.
func (p *App) createUpload(c *gin.Context) {
	if !p.requireStore(c) {
		return
	}
	ctx := c.Request.Context()
	projectID := currentProject(c)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "multipart form body is required"})
		return
	}

	name := ""
	id := ""
	seen := map[string]bool{}
	var size int64
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "malformed multipart body"})
			return
		}
		switch part.FormName() {
		case "name":
			if name != "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "name is given more than once"})
				return
			}
			raw, err := io.ReadAll(io.LimitReader(part, 256))
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "malformed multipart body"})
				return
			}
			name = string(raw)
			if err := upload.ValidateName(name); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			existing, err := p.repos.Upload.GetByName(ctx, projectID, name)
			if err != nil {
				httpx.InternalError(c, err)
				return
			}
			if existing != nil {
				c.JSON(http.StatusConflict, gin.H{"error": errUploadNameTaken(name).Error()})
				return
			}
			id = uuid.NewString()
		case "files":
			if id == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "the name field must come before the files"})
				return
			}
			rel, err := objectkey.CleanUploadPath(partFilename(part))
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			if seen[rel] {
				c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("file path %q is given more than once", rel)})
				return
			}
			seen[rel] = true
			n, err := putUploadFile(ctx, p.store, objectkey.Upload(projectID, id)+rel, part)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("request body too large (max %d bytes)", tooLarge.Limit)})
					return
				}
				httpx.InternalError(c, err, "store upload file")
				return
			}
			size += n
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("unexpected form field %q", part.FormName())})
			return
		}
	}
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}
	if len(seen) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at least one file is required"})
		return
	}

	u := &upload.Upload{ProjectID: projectID, ID: id, Name: name, FileCount: len(seen), SizeBytes: size, CreatedAt: time.Now().UTC()}
	if identity, ok := security.IdentityFromContext(ctx); ok && identity != nil {
		u.CreatedBy = identity.ID
	}
	if err := p.repos.Upload.Create(ctx, u); err != nil {
		if errors.Is(err, upload.ErrNameTaken) {
			c.JSON(http.StatusConflict, gin.H{"error": errUploadNameTaken(name).Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusCreated, u)
}

// partFilename returns a file part's filename as sent. Part.FileName keeps
// only the base name, but a folder pick sends the file's path inside the
// folder there.
func partFilename(part *multipart.Part) string {
	_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}
	return params["filename"]
}

// putUploadFile spools one part to a temporary file so the store gets a
// seekable body with a known size (S3 needs one over plain HTTP), then
// writes it. It returns the file's size.
func putUploadFile(ctx context.Context, store storage.Store, key string, r io.Reader) (int64, error) {
	tmp, err := os.CreateTemp("", "piper-upload-*")
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, r)
	if err != nil {
		return 0, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	return n, store.Put(ctx, key, tmp, n)
}
