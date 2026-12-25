package execplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/template"
)

// registerFileRoutes mounts the project's file browser
// (docs/design/project-files.md): what the store holds under the project's
// prefix, read from the store alone. A path is relative to the project.
func (p *App) registerFileRoutes(routes project.RoleRoutes) {
	routes.Admin.GET("/files", p.listFiles)
	routes.Admin.GET("/files/*path", p.downloadFile)
	routes.Admin.DELETE("/files/*path", p.deleteFile)
}

// FileEntry is one row of a folder: a file, or a folder with the total size
// and the newest change of what is in it.
type FileEntry struct {
	// Path is relative to the project; a folder's ends in "/".
	Path       string    `json:"path"`
	IsDir      bool      `json:"is_dir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	// Label names what an id folder (runs/<id>/, uploads/<id>/,
	// snapshots/<id>/) belongs to: the pipeline, the upload, the template
	// version. Empty for every other entry.
	Label string `json:"label"`
	// Unused marks an id folder that belongs to nothing any more.
	Unused bool `json:"unused"`
}

// GET /files?prefix=&limit=&offset= lists one level. The page's folders are
// read for their size only after paging.
func (p *App) listFiles(c *gin.Context) {
	ctx := c.Request.Context()
	projectID := currentProject(c)
	root := objectkey.Project(projectID)
	key := root
	folder := strings.Trim(c.Query("prefix"), "/")
	if folder != "" {
		file, err := objectkey.File(projectID, folder+"/")
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		key = file
	}
	objs, err := p.store.List(ctx, key, "/")
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	// A project's own folders exist before anything is in them.
	if len(objs) == 0 && strings.Contains(folder, "/") {
		httpx.Error(c, http.StatusNotFound, "folder not found")
		return
	}
	entries := make([]FileEntry, 0, len(objs))
	for _, obj := range objs {
		entries = append(entries, FileEntry{Path: strings.TrimPrefix(obj.Key, root), IsDir: obj.IsDir, Size: obj.Size, ModifiedAt: obj.ModifiedAt})
	}
	names, err := p.folderNames(ctx, projectID, folder)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	sortFiles(entries, names)

	limit, offset := httpx.ParseLimitOffset(c)
	httpx.SetTotalCountHeader(c, limit, len(entries))
	if limit > 0 {
		entries = entries[min(offset, len(entries)):min(offset+limit, len(entries))]
	}
	for i := range entries {
		if err := p.measureFolder(ctx, root, &entries[i]); err != nil {
			httpx.InternalError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, entries)
}

// folderName is what an id folder belongs to and its place in the list.
type folderName struct {
	label string
	order int
}

// folderNames names the id folders of folder (runs, uploads or snapshots)
// by their path; nil for any other folder. Runs come newest first, the
// others by name.
func (p *App) folderNames(ctx context.Context, projectID, folder string) (map[string]folderName, error) {
	names := map[string]folderName{}
	add := func(id, label string) {
		names[folder+"/"+id+"/"] = folderName{label: label, order: len(names)}
	}
	switch folder {
	case objectkey.RunsFolder:
		runs, err := p.repos.Run.List(ctx, projectID, run.RunFilter{})
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			add(r.ID, r.PipelineName)
		}
	case objectkey.UploadsFolder:
		uploads, err := p.repos.Upload.List(ctx, projectID, 0, 0)
		if err != nil {
			return nil, err
		}
		for _, u := range uploads {
			add(u.ID, u.Name)
		}
	case objectkey.SnapshotsFolder:
		versions, err := template.AllVersions(ctx, p.repos.PipelineTemplate, projectID)
		if err != nil {
			return nil, err
		}
		for _, t := range versions {
			if t.SnapshotID != "" {
				add(t.SnapshotID, fmt.Sprintf("%s v%d", t.Name, t.Version))
			}
		}
	default:
		return nil, nil
	}
	return names, nil
}

// sortFiles labels the entries and orders them. Id folders keep the order of
// names, those that belong to nothing last; elsewhere folders come before
// files, by path.
func sortFiles(entries []FileEntry, names map[string]folderName) {
	if names != nil {
		for i := range entries {
			name, known := names[entries[i].Path]
			entries[i].Label = name.label
			entries[i].Unused = !known
		}
	}
	slices.SortFunc(entries, func(a, b FileEntry) int {
		switch {
		case a.Unused != b.Unused:
			return boolOrder(b.Unused)
		case names != nil && !a.Unused:
			return names[a.Path].order - names[b.Path].order
		case a.IsDir != b.IsDir:
			return boolOrder(a.IsDir)
		}
		return strings.Compare(a.Path, b.Path)
	})
}

// boolOrder sorts the entry first is true for before the other.
func boolOrder(first bool) int {
	if first {
		return -1
	}
	return 1
}

func (p *App) measureFolder(ctx context.Context, root string, entry *FileEntry) error {
	if !entry.IsDir {
		return nil
	}
	objs, err := p.store.List(ctx, root+entry.Path, "")
	if err != nil {
		return err
	}
	for _, obj := range objs {
		entry.Size += obj.Size
		if obj.ModifiedAt.After(entry.ModifiedAt) {
			entry.ModifiedAt = obj.ModifiedAt
		}
	}
	return nil
}

// GET /files/*path
func (p *App) downloadFile(c *gin.Context) {
	key, err := objectkey.File(currentProject(c), strings.TrimPrefix(c.Param("path"), "/"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	p.downloadStored(c, key)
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

// DELETE /files/*path deletes a file, or a folder with everything in it. The
// owner of the path's folder decides and deletes; nothing is deleted here.
func (p *App) deleteFile(c *gin.Context) {
	ctx := c.Request.Context()
	projectID := currentProject(c)
	rel := strings.TrimPrefix(c.Param("path"), "/")
	if _, err := objectkey.File(projectID, rel); err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	folder, id, rest := objectkey.SplitFile(rel)
	var remove func() (found bool, err error)
	switch folder {
	case objectkey.RunsFolder:
		remove = func() (bool, error) { return p.runs.DeleteRunFiles(ctx, projectID, id, rest) }
	case objectkey.UploadsFolder:
		remove = func() (bool, error) { return p.deleteUploadFiles(ctx, projectID, id, rest) }
	case objectkey.SnapshotsFolder:
		remove = func() (bool, error) {
			return template.DeleteSnapshotFiles(ctx, p.repos.PipelineTemplate, p.store, projectID, id, rest)
		}
	default:
		httpx.Error(c, http.StatusNotFound, "file not found")
		return
	}
	if id == "" {
		httpx.Error(c, http.StatusBadRequest, "choose what to delete inside "+folder)
		return
	}
	found, err := remove()
	if err != nil {
		writeDeleteError(c, err)
		return
	}
	if !found {
		httpx.Error(c, http.StatusNotFound, "file not found")
		return
	}
	c.Status(http.StatusNoContent)
}

// writeDeleteError answers 409 with the owner's reason when the files are in
// use, else 500.
func writeDeleteError(c *gin.Context, err error) {
	var inUse *storage.InUseError
	if errors.As(err, &inUse) {
		httpx.Error(c, http.StatusConflict, inUse.Reason)
		return
	}
	httpx.InternalError(c, err)
}
