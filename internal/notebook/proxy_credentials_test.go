package notebook

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// browserCredentialHeaders is what a signed-in browser sends to Piper: the
// access cookie (path /), the refresh cookie, a bearer token, and the
// workload's own cookie.
func browserCredentialHeaders() http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer piper-jwt")
	h.Set("Cookie", security.AccessCookie+"=piper-jwt; "+security.RefreshCookie+"=piper-refresh; _xsrf=workload-xsrf")
	return h
}

func assertOnlyWorkloadCredentials(t *testing.T, got http.Header) {
	t.Helper()
	if v := got.Values("Authorization"); len(v) != 0 {
		t.Errorf("upstream Authorization = %q, want none", v)
	}
	if v, want := got.Values("Cookie"), "_xsrf=workload-xsrf"; len(v) != 1 || v[0] != want {
		t.Errorf("upstream Cookie = %q, want only %q", v, want)
	}
}

func notebookProxyServer(t *testing.T, endpoint string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(notebookProxyRouter(t, endpoint))
	t.Cleanup(srv.Close)
	return srv
}

func notebookProxyRouter(t *testing.T, endpoint string) http.Handler {
	t.Helper()
	repo := newFakeRepo()
	if err := repo.Create(context.Background(), &NotebookServer{
		ProjectID: "proj", Name: "nb", Status: StatusRunning, Endpoint: endpoint, Token: "tok",
	}); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: c.Param("project_id"), Role: security.ProjectRoleMember})
		c.Request = c.Request.WithContext(ctx)
	})
	NewHandler(HandlerDeps{Notebooks: repo}).RegisterProxyRoutes(group)
	return router
}

// TestProxyNotebookStripsPiperCredentials: Jupyter runs user code, so it
// must never see the browser's Piper session. Its own cookie and the token
// query parameter Piper injects still reach it.
func TestProxyNotebookStripsPiperCredentials(t *testing.T) {
	seen := make(chan *http.Request, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	srv := notebookProxyServer(t, upstream.URL)

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/projects/proj/notebooks/nb/proxy/lab?theme=dark", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = browserCredentialHeaders()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	got := <-seen
	assertOnlyWorkloadCredentials(t, got.Header)
	if q := got.URL.Query(); q.Get("token") != "tok" || q.Get("theme") != "dark" {
		t.Errorf("upstream query = %q, want token=tok and theme=dark", got.URL.RawQuery)
	}
}

// TestProxyNotebookWebSocketStripsPiperCredentials covers the kernel
// channel upgrade, which takes the same path as plain HTTP.
func TestProxyNotebookWebSocketStripsPiperCredentials(t *testing.T) {
	seen := make(chan http.Header, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Clone()
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = rw.Flush()
	}))
	defer upstream.Close()
	srv := notebookProxyServer(t, upstream.URL)

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var b strings.Builder
	fmt.Fprintf(&b, "GET /projects/proj/notebooks/nb/proxy/api/kernels/k1/channels HTTP/1.1\r\nHost: %s\r\n", u.Host)
	b.WriteString("Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n")
	for name, values := range browserCredentialHeaders() {
		for _, v := range values {
			fmt.Fprintf(&b, "%s: %s\r\n", name, v)
		}
	}
	b.WriteString("\r\n")
	if _, err := conn.Write([]byte(b.String())); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	assertOnlyWorkloadCredentials(t, <-seen)
}
