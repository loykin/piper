package objectkey

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzPathsStayInTheProject: whatever a request names, the key it becomes is
// the project's, and so is the folder of this host made from the key.
//
//	go test ./internal/objectkey -run '^$' -fuzz FuzzPathsStayInTheProject -fuzztime 1m
func FuzzPathsStayInTheProject(f *testing.F) {
	for _, s := range []string{"runs/r1/model", "../q/x", `..\q\x`, "a//b", "./a", "a/", " a", "/etc/passwd", "a/../../q", "\x00", ".."} {
		f.Add(s)
	}
	root := filepath.FromSlash("/data/work")
	home := LocalPath(root, Project("p"))
	f.Fuzz(func(t *testing.T, rel string) {
		inside := func(key string) {
			if p, ok := ProjectOf(key); !ok || p != "p" {
				t.Errorf("%q became %q, of project %q", rel, key, p)
			}
			path := LocalPath(root, key)
			if back, err := filepath.Rel(home, path); err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
				t.Errorf("%q became the folder %q, outside %q", rel, path, home)
			}
		}
		if key, err := File("p", rel); err == nil {
			inside(key)
		}
		if clean, err := CleanUploadPath(rel); err == nil {
			inside(Upload("p", "u") + clean)
		}
	})
}
