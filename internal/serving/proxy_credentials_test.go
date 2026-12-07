package serving

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/security"
)

// TestProxyStripsPiperCredentials: the model server runs user code, so it
// must never see the caller's Piper session cookie or bearer token. Its own
// cookies and query parameters still reach it.
func TestProxyStripsPiperCredentials(t *testing.T) {
	seen := make(chan *http.Request, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	repo := newStubServingRepo(&Service{Name: "demo", Status: StatusRunning, Endpoint: upstream.URL})
	router := gin.New()
	NewHandler(HandlerDeps{Proxy: NewProxy(repo)}).RegisterProxyRoutes(router.Group("/projects/:project_id"))
	server := httptest.NewServer(router)
	defer server.Close()

	req, err := http.NewRequest(http.MethodPost, server.URL+"/projects/proj/services/predict/demo/v1/models/m:predict?verbose=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer piper-jwt")
	req.Header.Set("Cookie", security.AccessCookie+"=piper-jwt; "+security.RefreshCookie+"=piper-refresh; model_session=abc")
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
	if v := got.Header.Values("Cookie"); len(v) != 1 || v[0] != "model_session=abc" {
		t.Errorf("upstream Cookie = %q, want only model_session=abc", v)
	}
	if got.URL.RawQuery != "verbose=1" {
		t.Errorf("upstream query = %q, want verbose=1", got.URL.RawQuery)
	}
}
