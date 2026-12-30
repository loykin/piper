package notebook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/project"
)

func TestListNotebookCells(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	for name, content := range map[string]string{
		"nb.ipynb": `{"nbformat":4,"nbformat_minor":5,"metadata":{},"cells":[
			{"cell_type":"markdown","metadata":{"tags":["parameters"]},"source":"# title"},
			{"cell_type":"code","metadata":{"tags":["parameters"]},"source":["lr = 0.1\n","n = 3"],"outputs":[{"output_type":"stream","name":"stdout","text":"secret output"}],"execution_count":1},
			{"cell_type":"code","metadata":{},"source":"other = 1","outputs":[],"execution_count":null}]}`,
		"broken.ipynb":  `not json`,
		".hidden.ipynb": `{}`,
		"key.txt":       `secret`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(dir, "link.ipynb")); err != nil {
		t.Fatal(err)
	}
	vols := newFakeVols()
	if err := vols.Create(context.Background(), &NotebookVolume{ID: "vol-1", ProjectID: "proj", WorkDir: dir}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(HandlerDeps{Volumes: vols, Notebooks: newFakeRepo(), Workspace: LocalWorkspaceReader{}})
	for _, tc := range []struct {
		project, path, tag string
		code               int
		want               string
	}{
		{"proj", "nb.ipynb", "parameters", http.StatusOK, `[{"source":"lr = 0.1\nn = 3"}]`},
		{"proj", "nb.ipynb", "none", http.StatusOK, `[]`},
		{"proj", "nb.ipynb", "", http.StatusBadRequest, ""},
		{"proj", "key.txt", "parameters", http.StatusBadRequest, ""},
		{"proj", "../nb.ipynb", "parameters", http.StatusBadRequest, ""},
		{"proj", ".hidden.ipynb", "parameters", http.StatusBadRequest, ""},
		{"proj", "missing.ipynb", "parameters", http.StatusNotFound, ""},
		{"proj", "broken.ipynb", "parameters", http.StatusUnprocessableEntity, ""},
		{"proj", "link.ipynb", "parameters", http.StatusConflict, ""},
		{"other", "nb.ipynb", "parameters", http.StatusNotFound, ""},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodGet, "/?"+url.Values{"path": {tc.path}, "tag": {tc.tag}}.Encode(), nil)
		c.Request = req.WithContext(project.WithContext(req.Context(), project.Context{ID: tc.project}))
		c.Params = gin.Params{{Key: "id", Value: "vol-1"}}
		h.listNotebookCells(c)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s %q tag %q = %d %s, want %d %s", tc.project, tc.path, tc.tag, w.Code, w.Body.String(), tc.code, tc.want)
		}
	}
}
