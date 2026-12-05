// Package objectkey is the only code that builds a storage key
// (docs/design/project-isolation.md §1). Inputs other than an upload's file
// path are server-generated or already-validated identifiers, so a bad
// segment is a programming error and panics; an upload's file path is user
// input and is cleaned with CleanUploadPath.
package objectkey

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// Project is the prefix of every key a project owns: "projects/<p>/".
func Project(p string) string {
	return "projects/" + segment(p) + "/"
}

// Upload is the folder of one upload: "projects/<p>/uploads/<id>/". The id
// is server-generated per upload request, so two uploads never share it.
func Upload(p, uploadID string) string {
	return Project(p) + "uploads/" + segment(uploadID) + "/"
}

// CleanUploadPath validates and normalizes a file's path inside an upload
// (the filename a browser folder pick sends). Backslashes become slashes,
// a leading "/" and "." segments are dropped; ".." and an empty path are
// rejected.
func CleanUploadPath(rel string) (string, error) {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	for _, s := range strings.Split(rel, "/") {
		if s == ".." {
			return "", fmt.Errorf("invalid file path %q: \"..\" is not allowed", rel)
		}
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if cleaned == "" || cleaned == "." {
		return "", errors.New("file path is required")
	}
	return cleaned, nil
}

func segment(s string) string {
	if s == "" || s == "." || s == ".." || strings.Contains(s, "/") {
		panic(fmt.Sprintf("objectkey: invalid key segment %q", s))
	}
	return s
}
