package execplane

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// systemOwner is a Member whose system routes the Home relays: the Local
// Member over the in-process transport, or a remote Member over the real
// tunnel.
type systemOwner struct {
	name     string
	memberID string
	home     *App // the Home's Local Member
	member   *App // the Member whose system routes are served
	router   *gin.Engine
}

func systemOwners(t *testing.T) []systemOwner {
	t.Helper()
	local := newTestPiper(t, Config{OutputDir: t.TempDir()})
	localRouter := homeOf(local).router(nil, controlplane.Routing{}).(*gin.Engine)

	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	member := newTestMember(t, Config{OutputDir: t.TempDir(), Storage: StorageConfig{URL: fakeS3URL(t, healthyS3, "test-access-key", "test-secret-key")}})
	tunnel := startTunnelHome(t, map[string]string{"member-1": "secret"})
	tunnel.enroll(t, member, "member-1", "secret")
	return []systemOwner{
		{name: "in-process Local Member", memberID: project.LocalMemberID, home: local, member: local, router: localRouter},
		{name: "remote Member over the tunnel", memberID: "member-1", home: home, member: member, router: tunnel.homeRouter(t, home)},
	}
}

func serveSystem(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// The Member-scoped system routes reach the named Member over both
// transports: its settings, its backends and its system credentials,
// never the Home's Local Member's.
func TestMemberSystemRoutesRelayToTheNamedMember(t *testing.T) {
	for _, owner := range systemOwners(t) {
		t.Run(owner.name, func(t *testing.T) {
			base := "/api/system/federation/members/" + owner.memberID

			rec := serveSystem(owner.router, http.MethodGet, base+"/settings", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET settings = %d: %s", rec.Code, rec.Body.String())
			}
			var settings SystemSettings
			if err := json.Unmarshal(rec.Body.Bytes(), &settings); err != nil {
				t.Fatal(err)
			}
			if want := owner.member.Settings().Runtime.Type; settings.Runtime.Type != want {
				t.Fatalf("runtime.type = %q, want the Member's %q", settings.Runtime.Type, want)
			}

			rec = serveSystem(owner.router, http.MethodGet, base+"/backends", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET backends = %d: %s", rec.Code, rec.Body.String())
			}
			var backends MemberBackends
			if err := json.Unmarshal(rec.Body.Bytes(), &backends); err != nil {
				t.Fatal(err)
			}
			if want := storageScheme(owner.member.storageURL); backends.ArtifactStore.Backend != want {
				t.Fatalf("artifact_store.backend = %q, want the Member's %q", backends.ArtifactStore.Backend, want)
			}
			if backends.ArtifactStore.Health.State != BackendHealthy {
				t.Fatalf("artifact_store.health = %+v, want healthy", backends.ArtifactStore.Health)
			}
			if rec := serveSystem(owner.router, http.MethodPut, base+"/backends", `{}`); rec.Code != http.StatusNotFound {
				t.Fatalf("PUT backends = %d, want 404 (no such route): %s", rec.Code, rec.Body.String())
			}

			created := serveSystem(owner.router, http.MethodPost, base+"/credentials",
				`{"name":"system-token","kind":"generic","data":{"token":"secret"}}`)
			if created.Code != http.StatusCreated {
				t.Fatalf("POST credentials = %d: %s", created.Code, created.Body.String())
			}
			ctx := context.Background()
			if got, err := owner.member.credentials.Get(ctx, project.SystemID, "system-token"); err != nil || got == nil {
				t.Fatalf("credential on the named Member = %+v, %v", got, err)
			}
			if owner.home != owner.member {
				if got, err := owner.home.credentials.Get(ctx, project.SystemID, "system-token"); err == nil && got != nil {
					t.Fatalf("system credential leaked onto the Home's Local Member: %+v", got)
				}
			}
			listed := serveSystem(owner.router, http.MethodGet, base+"/credentials", "")
			if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"system-token"`) || strings.Contains(listed.Body.String(), "secret") {
				t.Fatalf("GET credentials = %d: %s", listed.Code, listed.Body.String())
			}
			if rec := serveSystem(owner.router, http.MethodDelete, base+"/credentials/system-token", ""); rec.Code != http.StatusNoContent {
				t.Fatalf("DELETE credential = %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// A Member the Home does not know answers 404; a configured Member that
// is not connected answers 503.
func TestMemberSystemRoutesUnknownAndOfflineMembers(t *testing.T) {
	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	tunnel := startTunnelHome(t, map[string]string{"member-offline": "secret"})
	router := tunnel.homeRouter(t, home)
	if rec := serveSystem(router, http.MethodGet, "/api/system/federation/members/no-such-member/settings", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown Member = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if rec := serveSystem(router, http.MethodGet, "/api/system/federation/members/member-offline/settings", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline Member = %d, want 503: %s", rec.Code, rec.Body.String())
	}

	// A Home without a Local Member has no member-local.
	controlOnly := newTestHome(t, nil, controlplane.Config{})
	if rec := serveSystem(controlOnly.router(nil, controlplane.Routing{}), http.MethodGet, "/api/system/federation/members/"+project.LocalMemberID+"/settings", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("member-local on a Home without one = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// The Home's members API reports each Member's connection state: the
// Local Member is always connected, an enrolled remote Member is connected
// since its enrollment, and a configured one that never enrolled is
// never_connected.
func TestFederationMembersReportConnectionState(t *testing.T) {
	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	member := newTestMember(t, Config{OutputDir: t.TempDir()})
	tunnel := startTunnelHome(t, map[string]string{"member-1": "secret", "member-idle": "other"})
	tunnel.enroll(t, member, "member-1", "secret")
	router := tunnel.homeRouter(t, home)

	rec := serveSystem(router, http.MethodGet, "/api/system/federation/members", "")
	var members []struct {
		ID             string  `json:"id"`
		Connection     string  `json:"connection"`
		ConnectedAt    *string `json:"connected_at"`
		DisconnectedAt *string `json:"disconnected_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &members); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("GET members = %d: %s (%v)", rec.Code, rec.Body.String(), err)
	}
	got := map[string]string{}
	for _, m := range members {
		got[m.ID] = m.Connection
		if (m.ConnectedAt != nil) != (m.ID == "member-1") || m.DisconnectedAt != nil {
			t.Errorf("%s: connected_at=%v disconnected_at=%v", m.ID, m.ConnectedAt, m.DisconnectedAt)
		}
	}
	want := map[string]string{project.LocalMemberID: "connected", "member-1": "connected", "member-idle": "never_connected"}
	if len(got) != len(want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	for id, state := range want {
		if got[id] != state {
			t.Errorf("%s connection = %q, want %q", id, got[id], state)
		}
	}
}

// denySystemProvider authenticates every request as a user who is not a
// system admin.
type denySystemProvider struct{ testSecurityProvider }

func (denySystemProvider) AuthorizeSystem(context.Context, *security.Identity) error {
	return errors.New("not a system admin")
}

// The Home relays Member system routes only for system admins.
func TestMemberSystemRoutesRequireSystemAdmin(t *testing.T) {
	provider := &denySystemProvider{testSecurityProvider{identity: &security.Identity{ID: "user-1"}}}
	p := newTestPiperWithAuth(t, Config{OutputDir: t.TempDir()}, controlplane.AuthConfig{Authenticator: provider, Authorizer: provider})
	router := p.Handler(nil)
	for _, path := range []string{"/settings", "/backends", "/credentials"} {
		if rec := serveSystem(router, http.MethodGet, "/api/system/federation/members/"+project.LocalMemberID+path, ""); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s as a non-admin = %d, want 403: %s", path, rec.Code, rec.Body.String())
		}
	}
}

// The Member serves its system router only to a system delegation (empty
// project id) with the admin role, and a system delegation reaches nothing
// but the system router.
func TestMemberSystemRouterAcceptsOnlySystemDelegations(t *testing.T) {
	p := newTestMember(t, Config{OutputDir: t.TempDir()})
	if err := p.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	transport := p.InProcess(testHomeID)
	serve := func(auth memberclient.AuthContext, projectID, path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		ref := project.ProjectRef{HomeID: testHomeID, MemberID: project.LocalMemberID, ProjectID: projectID}
		if err := transport.ServeProjectHTTP(context.Background(), auth, ref, rec, httptest.NewRequest(http.MethodGet, path, nil)); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	admin := memberclient.AuthContext{ActorID: "admin", Role: security.ProjectRoleAdmin}
	if rec := serve(admin, "", "/system/settings"); rec.Code != http.StatusOK {
		t.Fatalf("system delegation = %d: %s", rec.Code, rec.Body.String())
	}
	for _, role := range []security.ProjectRole{security.ProjectRoleMember, security.ProjectRoleViewer, 0} {
		if rec := serve(memberclient.AuthContext{ActorID: "user", Role: role}, "", "/system/settings"); rec.Code != http.StatusForbidden {
			t.Errorf("system delegation with role %d = %d, want 403: %s", role, rec.Code, rec.Body.String())
		}
	}
	if rec := serve(admin, "project-1", "/system/settings"); rec.Code != http.StatusNotFound {
		t.Fatalf("project delegation on a system path = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if rec := serve(admin, "", "/projects/project-1/runs"); rec.Code != http.StatusNotFound {
		t.Fatalf("system delegation on a project path = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}
