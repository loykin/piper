package execplane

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
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/upload"
)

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
func (p *App) registerUploadRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/uploads", p.listUploads)
	routes.Viewer.GET("/uploads/:name", p.getUpload)
	routes.Viewer.GET("/uploads/:name/files/*path", p.downloadUploadFile)
	routes.Member.POST("/uploads", p.createUpload)
	routes.Member.DELETE("/uploads/:name", p.deleteUpload)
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
	c.JSON(http.StatusOK, upload.NewResponses(list))
}

// GET /uploads/:name
func (p *App) getUpload(c *gin.Context) {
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
	files := make([]upload.File, 0, len(objs))
	for _, obj := range objs {
		files = append(files, upload.File{Path: strings.TrimPrefix(obj.Key, prefix), Size: obj.Size})
	}
	c.JSON(http.StatusOK, upload.NewDetailResponse(u, files))
}

// GET /uploads/:name/files/*path
func (p *App) downloadUploadFile(c *gin.Context) {
	rel, err := objectkey.CleanUploadPath(c.Param("path"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	u := p.lookupUpload(c)
	if u == nil {
		return
	}
	p.downloadStored(c, objectkey.Upload(u.ProjectID, u.ID)+rel)
}

// DELETE /uploads/:name
func (p *App) deleteUpload(c *gin.Context) {
	u := p.lookupUpload(c)
	if u == nil {
		return
	}
	if err := p.removeUpload(c.Request.Context(), u); err != nil {
		writeDeleteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// removeUpload is the one delete of an upload. It refuses one a service
// names, whatever the service's status: a running service reads the files and
// Restart deploys them again. The row goes first: it is the only "this
// upload exists" fact, so once it is gone nothing reads the files. A failure
// to delete them is logged; they show as unused on the Files page.
func (p *App) removeUpload(ctx context.Context, u *upload.Upload) error {
	services, err := p.repos.Serving.List(ctx, u.ProjectID, 0, 0)
	if err != nil {
		return err
	}
	label := serving.ModelRef{FromUpload: u.Name}.Label()
	for _, svc := range services {
		if svc.Artifact == label {
			return &storage.InUseError{Reason: fmt.Sprintf("service %q uses upload %q; delete the service or deploy another model first", svc.Name, u.Name)}
		}
	}
	if err := p.repos.Upload.Delete(ctx, u.ProjectID, u.ID); err != nil {
		return err
	}
	if _, err := deleteStored(ctx, p.store, p.cfg.OutputDir, objectkey.Upload(u.ProjectID, u.ID)); err != nil {
		slog.Warn("delete upload files failed", "project_id", u.ProjectID, "upload", u.Name, "upload_id", u.ID, "err", err)
	}
	return nil
}

// deleteUploadFiles deletes rel inside the files of upload id for the Files
// page: the whole upload, or anything whose upload is gone. An upload never
// changes, so a part of one is refused.
func (p *App) deleteUploadFiles(ctx context.Context, projectID, id, rel string) (found bool, err error) {
	uploads, err := p.repos.Upload.List(ctx, projectID, 0, 0)
	if err != nil {
		return false, err
	}
	for _, u := range uploads {
		if u.ID != id {
			continue
		}
		if rel != "" {
			return false, &storage.InUseError{Reason: fmt.Sprintf("an upload never changes; delete the whole upload %q instead", u.Name)}
		}
		return true, p.removeUpload(ctx, u)
	}
	return deleteStored(ctx, p.store, p.cfg.OutputDir, objectkey.Upload(projectID, id)+rel)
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
	ctx := c.Request.Context()
	projectID := currentProject(c)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "multipart form body is required")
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
			httpx.Error(c, http.StatusBadRequest, "malformed multipart body")
			return
		}
		switch part.FormName() {
		case "name":
			if name != "" {
				httpx.Error(c, http.StatusBadRequest, "name is given more than once")
				return
			}
			raw, err := io.ReadAll(io.LimitReader(part, 256))
			if err != nil {
				httpx.Error(c, http.StatusBadRequest, "malformed multipart body")
				return
			}
			name = string(raw)
			if err := upload.ValidateName(name); err != nil {
				httpx.Error(c, http.StatusBadRequest, err.Error())
				return
			}
			existing, err := p.repos.Upload.GetByName(ctx, projectID, name)
			if err != nil {
				httpx.InternalError(c, err)
				return
			}
			if existing != nil {
				httpx.Error(c, http.StatusConflict, errUploadNameTaken(name).Error())
				return
			}
			id = uuid.NewString()
		case "files":
			if id == "" {
				httpx.Error(c, http.StatusBadRequest, "the name field must come before the files")
				return
			}
			rel, err := objectkey.CleanUploadPath(partFilename(part))
			if err != nil {
				httpx.Error(c, http.StatusBadRequest, err.Error())
				return
			}
			if seen[rel] {
				httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("file path %q is given more than once", rel))
				return
			}
			seen[rel] = true
			n, err := putUploadFile(ctx, p.store, objectkey.Upload(projectID, id)+rel, part)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					httpx.Error(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body too large (max %d bytes)", tooLarge.Limit))
					return
				}
				httpx.InternalError(c, err, "store upload file")
				return
			}
			size += n
		default:
			httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("unexpected form field %q", part.FormName()))
			return
		}
	}
	if name == "" {
		httpx.Error(c, http.StatusBadRequest, "name is required")
		return
	}
	if len(seen) == 0 {
		httpx.Error(c, http.StatusBadRequest, "at least one file is required")
		return
	}

	u := &upload.Upload{ProjectID: projectID, ID: id, Name: name, FileCount: len(seen), SizeBytes: size, CreatedAt: time.Now().UTC()}
	if identity, ok := security.IdentityFromContext(ctx); ok && identity != nil {
		u.CreatedBy = identity.ID
	}
	if err := p.repos.Upload.Create(ctx, u); err != nil {
		if errors.Is(err, upload.ErrNameTaken) {
			httpx.Error(c, http.StatusConflict, errUploadNameTaken(name).Error())
			return
		}
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusCreated, upload.NewResponse(u))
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
