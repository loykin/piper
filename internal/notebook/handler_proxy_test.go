package notebook

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

type recordingWorkspaceReader struct {
	listedPath string
	files      []WorkspaceFile
	listCalls  int
}

func (r *recordingWorkspaceReader) Stat(context.Context, *NotebookVolume, string) (bool, int64, error) {
	return false, 0, nil
}

func (r *recordingWorkspaceReader) Open(context.Context, *NotebookVolume, string) (io.ReadCloser, error) {
	return nil, os.ErrNotExist
}

func (r *recordingWorkspaceReader) ListFiles(_ context.Context, _ *NotebookVolume, path string) ([]WorkspaceFile, error) {
	r.listCalls++
	r.listedPath = path
	return r.files, nil
}

// TestProxyNotebookReverseProxiesDirectRuntimeEndpoint is a regression test:
// direct-runtime notebooks (docker/baremetal, see
// internal/notebook/dispatch/localdriver) report a plain http:// Endpoint, not a
// tunnel:// one. proxyNotebook must reverse-proxy straight to it instead of
// trying to parse it as tunnel://<agentID>?target=<addr> and failing with
// "invalid notebook endpoint".
//
// Routed through a real httptest.Server rather than a bare
// gin.CreateTestContext recorder: httputil.ReverseProxy (used inside
// tunnelproxy.ServeReverseProxy) probes the ResponseWriter for
// http.CloseNotifier support, and gin's writer wrapping a plain
// httptest.ResponseRecorder panics on that probe — an artifact of testing
// gin handlers directly, unrelated to the fix itself.
func TestProxyNotebookReverseProxiesDirectRuntimeEndpoint(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("upstream-body"))
	}))
	defer upstream.Close()

	repo := newFakeRepo()
	if err := repo.Create(context.Background(), &NotebookServer{
		ProjectID: "proj", Name: "nb", Status: StatusRunning, Endpoint: upstream.URL, Token: "tok",
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(HandlerDeps{Notebooks: repo})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any("/projects/:project_id/notebooks/:name/proxy/*path", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: c.Param("project_id")})
		c.Request = c.Request.WithContext(ctx)
		h.proxyNotebook(c)
	})
	srv := httptest.NewServer(router)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/projects/proj/notebooks/nb/proxy/lab")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, body)
	}
	if string(body) != "upstream-body" {
		t.Fatalf("body = %q, want upstream-body", body)
	}
}

// TestListVolumeFilesUsesLocalFilesystemWhenRuntimeIDEmpty is a regression
// test: direct-runtime notebook volumes (see
// internal/notebook/dispatch/localdriver.Driver.ProvisionVolume) deliberately
// leave NotebookVolume.RuntimeID empty, matching its documented "no specific
// worker owns it" meaning. listVolumeFiles must take the local-filesystem
// walk in that case rather than RPCing a worker ID that has no real
// connection registered for it.
func TestListVolumeFilesUsesLocalFilesystemWhenRuntimeIDEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hi"), 0644); err != nil {
		t.Fatal(err)
	}

	vols := newFakeVols()
	if err := vols.Create(context.Background(), &NotebookVolume{ID: "vol-1", ProjectID: "proj", WorkDir: dir}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(HandlerDeps{Volumes: vols, Notebooks: newFakeRepo(), Workspace: LocalWorkspaceReader{}})

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/notebook-volumes/vol-1/files", nil)
	ctx := project.WithContext(req.Context(), project.Context{ID: "proj"})
	c.Request = req.WithContext(ctx)
	c.Params = gin.Params{{Key: "id", Value: "vol-1"}}

	h.listVolumeFiles(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var files []string
	if err := json.Unmarshal(w.Body.Bytes(), &files); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range files {
		if f == "hello.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("files = %v, want to contain hello.txt", files)
	}
}

func TestListVolumeFilesUsesConfiguredWorkspaceReader(t *testing.T) {
	vols := newFakeVols()
	if err := vols.Create(context.Background(), &NotebookVolume{ID: "vol-1", ProjectID: "proj", WorkDir: ContainerWorkDir}); err != nil {
		t.Fatal(err)
	}
	workspace := &recordingWorkspaceReader{files: []WorkspaceFile{{Rel: "model.py", Size: 10}, {Rel: "notes.txt", Size: 4}}}
	h := NewHandler(HandlerDeps{Volumes: vols, Notebooks: newFakeRepo(), Workspace: workspace})

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/notebook-volumes/vol-1/files?path=src&ext=.py", nil)
	ctx := project.WithContext(req.Context(), project.Context{ID: "proj"})
	c.Request = req.WithContext(ctx)
	c.Params = gin.Params{{Key: "id", Value: "vol-1"}}
	c.Request.URL.RawQuery = "path=src&ext=.py"

	h.listVolumeFiles(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if workspace.listedPath != "src" {
		t.Fatalf("listed path = %q, want src", workspace.listedPath)
	}
	var files []string
	if err := json.Unmarshal(w.Body.Bytes(), &files); err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "src/model.py" {
		t.Fatalf("files = %v, want [src/model.py]", files)
	}
}

func TestListVolumeFilesRejectsTraversalBeforeReader(t *testing.T) {
	vols := newFakeVols()
	if err := vols.Create(context.Background(), &NotebookVolume{ID: "vol-1", ProjectID: "proj", WorkDir: ContainerWorkDir}); err != nil {
		t.Fatal(err)
	}
	workspace := &recordingWorkspaceReader{}
	h := NewHandler(HandlerDeps{Volumes: vols, Notebooks: newFakeRepo(), Workspace: workspace})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/notebook-volumes/vol-1/files?path=../secret", nil)
	ctx := project.WithContext(req.Context(), project.Context{ID: "proj"})
	c.Request = req.WithContext(ctx)
	c.Params = gin.Params{{Key: "id", Value: "vol-1"}}
	c.Request.URL.RawQuery = "path=../secret"
	h.listVolumeFiles(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if workspace.listCalls != 0 {
		t.Fatalf("workspace reader was called %d times", workspace.listCalls)
	}
}

// TestProxyNotebookRequiresMemberRole is a regression test for adversarial QA
// 2026-11-18 F17: the proxy group only guarantees ProjectRoleViewer, and a
// viewer reaching JupyterLab could start kernels and terminals — arbitrary
// code execution. The route itself must demand ProjectRoleMember.
func TestProxyNotebookRequiresMemberRole(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	repo := newFakeRepo()
	if err := repo.Create(context.Background(), &NotebookServer{
		ProjectID: "proj", Name: "nb", Status: StatusRunning, Endpoint: upstream.URL, Token: "tok",
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(HandlerDeps{Notebooks: repo})

	for _, tc := range []struct {
		role security.ProjectRole
		want int
	}{
		{security.ProjectRoleViewer, http.StatusForbidden},
		{security.ProjectRoleMember, http.StatusOK},
	} {
		gin.SetMode(gin.TestMode)
		router := gin.New()
		group := router.Group("/projects/:project_id", func(c *gin.Context) {
			ctx := project.WithContext(c.Request.Context(), project.Context{ID: c.Param("project_id"), Role: tc.role})
			c.Request = c.Request.WithContext(ctx)
		})
		h.RegisterProxyRoutes(group)
		srv := httptest.NewServer(router)

		resp, err := http.Post(srv.URL+"/projects/proj/notebooks/nb/proxy/api/kernels", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		srv.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("role %v: status = %d, want %d", tc.role, resp.StatusCode, tc.want)
		}
	}
}
