package membertunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/pkg/auth"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
)

// TestTunnelProjectHTTPStreamStripsPiperCredentials: the Member trusts Home
// by the signed envelope, never by the user's session, so the browser's Piper
// cookies and bearer token must not cross the tunnel. Other cookies (the
// workload's own) still reach the Member's proxy.
func TestTunnelProjectHTTPStreamStripsPiperCredentials(t *testing.T) {
	srv, addr := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	seen := make(chan http.Header, 1)
	projectMember := &fakeProjectClient{streamFn: func(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
		seen <- req.Header.Clone()
		w.WriteHeader(http.StatusOK)
		return nil
	}}
	cli := NewClient(Config{HomeURL: "http://" + addr, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, projectMember)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cli.Run(ctx) }()

	var remote projectclient.StreamClient
	if !waitUntilTunnel(2*time.Second, func() bool {
		candidate, ok := srv.Client("member-1")
		if !ok {
			return false
		}
		remote, ok = candidate.(projectclient.StreamClient)
		return ok
	}) {
		t.Fatal("HTTP stream client never became available")
	}
	req := httptest.NewRequest(http.MethodGet, "/projects/project-1/notebooks/demo/proxy/lab", nil)
	req.Header.Set("Authorization", "Bearer piper-jwt")
	req.Header.Set("Cookie", auth.AccessCookie+"=piper-jwt; "+auth.RefreshCookie+"=piper-refresh; _xsrf=workload-xsrf")
	rec := httptest.NewRecorder()
	if err := remote.ServeProjectHTTP(ctx, memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleMember}, project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "project-1"}, rec, req); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := <-seen
	if v := got.Values("Authorization"); len(v) != 0 {
		t.Errorf("Member saw Authorization = %q, want none", v)
	}
	if v := got.Values("Cookie"); len(v) != 1 || v[0] != "_xsrf=workload-xsrf" {
		t.Errorf("Member saw Cookie = %q, want only _xsrf=workload-xsrf", v)
	}
	if v := req.Header.Get("Authorization"); v == "" {
		t.Error("relay mutated the caller's request headers")
	}
}
