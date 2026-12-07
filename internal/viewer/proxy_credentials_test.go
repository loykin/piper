package viewer

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/storage"
)

// TestProxyViewerStripsPiperCredentials: a process viewer (TensorBoard)
// renders run artifacts a project member wrote, so it must never see the
// browser's Piper session. Its own cookies still reach it.
func TestProxyViewerStripsPiperCredentials(t *testing.T) {
	seen := make(chan *http.Request, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	repo.viewers["v-a"] = &Viewer{ID: "v-a", ProjectID: "project-a", Type: "fake", Status: StatusRunning, Endpoint: upstream.URL}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: "project-a"})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	NewHandler(NewManager(repo, newFakeRuns(), storage.NewMemStore()), repo).RegisterProxyRoutes(router.Group(""))
	server := httptest.NewServer(router)
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL+"/viewers/v-a/proxy/data/runs", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer piper-jwt")
	req.Header.Set("Cookie", security.AccessCookie+"=piper-jwt; "+security.RefreshCookie+"=piper-refresh; tb_session=abc")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	got := <-seen
	if v := got.Header.Values("Authorization"); len(v) != 0 {
		t.Errorf("upstream Authorization = %q, want none", v)
	}
	if v := got.Header.Values("Cookie"); len(v) != 1 || v[0] != "tb_session=abc" {
		t.Errorf("upstream Cookie = %q, want only tb_session=abc", v)
	}
}
