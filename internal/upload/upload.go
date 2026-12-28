// Package upload is a model a user put into a project: the folder
// objectkey.Upload(project, name) in the store, and nothing else. There is no
// row for it; the folder is the only "this upload exists" fact.
package upload

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/storage"
)

var nameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// ValidateName reports whether name is a valid upload name: one path
// segment matching [a-z0-9][a-z0-9._-]{0,127}.
func ValidateName(name string) error {
	if !nameRule.MatchString(name) {
		return fmt.Errorf("invalid upload name %q: use 1-128 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit", name)
	}
	return nil
}

// Get reads the upload name of the project; nil when there is none.
func Get(ctx context.Context, store storage.Store, projectID, name string) (*DetailResponse, error) {
	if ValidateName(name) != nil {
		return nil, nil
	}
	prefix := objectkey.Upload(projectID, name)
	objs, err := store.List(ctx, prefix, "")
	if err != nil || len(objs) == 0 {
		return nil, err
	}
	u := &DetailResponse{Response: Response{ProjectID: projectID, Name: name}, Files: make([]File, 0, len(objs))}
	for _, obj := range objs {
		u.add(obj)
		u.Files = append(u.Files, File{Path: strings.TrimPrefix(obj.Key, prefix), Size: obj.Size})
	}
	slices.SortFunc(u.Files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	return u, nil
}

// List reads the project's uploads, by name, in one listing of the store
// however many there are.
func List(ctx context.Context, store storage.Store, projectID string) ([]Response, error) {
	root := objectkey.Uploads(projectID)
	objs, err := store.List(ctx, root, "")
	if err != nil {
		return nil, err
	}
	byName := map[string]*Response{}
	for _, obj := range objs {
		name, _, inFolder := strings.Cut(strings.TrimPrefix(obj.Key, root), "/")
		if !inFolder || ValidateName(name) != nil {
			continue
		}
		if byName[name] == nil {
			byName[name] = &Response{ProjectID: projectID, Name: name}
		}
		byName[name].add(obj)
	}
	out := make([]Response, 0, len(byName))
	for _, u := range byName {
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b Response) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (u *Response) add(obj storage.ObjectInfo) {
	u.FileCount++
	u.SizeBytes += obj.Size
	if obj.ModifiedAt.After(u.ModifiedAt) {
		u.ModifiedAt = obj.ModifiedAt
	}
}

// Response is the API shape of an upload. ModifiedAt is the time of its newest
// file.
type Response struct {
	ProjectID  string    `json:"project_id"`
	Name       string    `json:"name"`
	FileCount  int       `json:"file_count"`
	SizeBytes  int64     `json:"size_bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// File is one file of an upload: its path inside the upload folder.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// DetailResponse is an upload plus its file list.
type DetailResponse struct {
	Response
	Files []File `json:"files"`
}
