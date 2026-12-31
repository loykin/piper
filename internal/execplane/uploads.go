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

	"github.com/gin-gonic/gin"

	"cmp"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/upload"
)

// errUploadNameTaken answers 409. The message tells the user the way out.
func errUploadNameTaken(name string) error {
	return fmt.Errorf("upload %s already exists; delete it or choose another name", name)
}

// uploadInUseError refuses the delete of an upload a service names; the API
// answers it as 409.
type uploadInUseError struct{ service, upload string }

func (e uploadInUseError) Error() string {
	return fmt.Sprintf("service %q uses upload %q; delete the service or deploy another model first", e.service, e.upload)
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
func (p *App) lookupUpload(c *gin.Context) *upload.DetailResponse {
	u, err := upload.Get(c.Request.Context(), p.store, currentProject(c), c.Param("name"))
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
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	list, err := upload.List(c.Request.Context(), p.store, currentProject(c))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	page, err := listing.Slice(list, q, func(u upload.Response) string { return u.Name }, map[string]func(a, b upload.Response) int{
		"name":        func(a, b upload.Response) int { return cmp.Compare(a.Name, b.Name) },
		"file_count":  func(a, b upload.Response) int { return cmp.Compare(a.FileCount, b.FileCount) },
		"size_bytes":  func(a, b upload.Response) int { return cmp.Compare(a.SizeBytes, b.SizeBytes) },
		"modified_at": func(a, b upload.Response) int { return a.ModifiedAt.Compare(b.ModifiedAt) },
	})
	httpx.WriteList(c, page, err, func(items []upload.Response) []upload.Response { return items })
}

// GET /uploads/:name
func (p *App) getUpload(c *gin.Context) {
	if u := p.lookupUpload(c); u != nil {
		c.JSON(http.StatusOK, u)
	}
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
	p.downloadStored(c, objectkey.Upload(u.ProjectID, u.Name)+rel)
}

// DELETE /uploads/:name
func (p *App) deleteUpload(c *gin.Context) {
	u := p.lookupUpload(c)
	if u == nil {
		return
	}
	if err := p.removeUpload(c.Request.Context(), u.ProjectID, u.Name); err != nil {
		var inUse uploadInUseError
		if errors.As(err, &inUse) {
			httpx.Error(c, http.StatusConflict, inUse.Error())
			return
		}
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// removeUpload deletes an upload. It refuses one a service names, whatever the
// service's status: a running service reads the files and Restart deploys them
// again.
func (p *App) removeUpload(ctx context.Context, projectID, name string) error {
	services, err := p.repos.Serving.List(ctx, projectID, listing.Query{})
	if err != nil {
		return err
	}
	label := serving.ModelRef{FromUpload: name}.Label()
	for _, svc := range services.Items {
		if svc.Artifact == label {
			return uploadInUseError{service: svc.Name, upload: name}
		}
	}
	_, err = deleteStored(ctx, p.store, p.cfg.OutputDir, objectkey.Upload(projectID, name))
	return err
}

// POST /uploads (multipart): a "name" field, then one or more "files"
// parts whose filename is the file's path inside the upload.
//
// A taken name answers 409 before anything is written. A request that fails
// takes back the files it wrote.
func (p *App) createUpload(c *gin.Context) {
	ctx := c.Request.Context()
	projectID := currentProject(c)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "multipart form body is required")
		return
	}

	name := ""
	seen := map[string]bool{}
	created := false
	defer func() {
		if len(seen) == 0 || created {
			return
		}
		// Also when the client went away.
		if _, err := deleteStored(context.WithoutCancel(ctx), p.store, p.cfg.OutputDir, objectkey.Upload(projectID, name)); err != nil {
			slog.Warn("delete files of a failed upload", "project_id", projectID, "upload", name, "err", err)
		}
	}()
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
			if err := upload.ValidateName(string(raw)); err != nil {
				httpx.Error(c, http.StatusBadRequest, err.Error())
				return
			}
			existing, err := upload.Get(ctx, p.store, projectID, string(raw))
			if err != nil {
				httpx.InternalError(c, err)
				return
			}
			if existing != nil {
				httpx.Error(c, http.StatusConflict, errUploadNameTaken(string(raw)).Error())
				return
			}
			name = string(raw)
		case "files":
			if name == "" {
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
			if err := putUploadFile(ctx, p.store, objectkey.Upload(projectID, name)+rel, part); err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					httpx.Error(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body too large (max %d bytes)", tooLarge.Limit))
					return
				}
				httpx.InternalError(c, err, "store upload file")
				return
			}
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

	u, err := upload.Get(ctx, p.store, projectID, name)
	if err != nil || u == nil {
		httpx.InternalError(c, errors.Join(err, errors.New("the uploaded files are not in the store")))
		return
	}
	created = true
	c.JSON(http.StatusCreated, u.Response)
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

// putUploadFile spools a request's file to a temporary file so the store gets a
// seekable body with a known size (S3 needs one over plain HTTP), then
// writes it.
func putUploadFile(ctx context.Context, store storage.Store, key string, r io.Reader) error {
	tmp, err := os.CreateTemp("", "piper-upload-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	n, err := io.Copy(tmp, r)
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return store.Put(ctx, key, tmp, n)
}
