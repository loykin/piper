package execplane

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/httpx"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/workloadlog"
)

// relayOwner is a project owner reached through the Home: the Local Member
// over the in-process transport, or a remote Member over the real tunnel.
type relayOwner struct {
	name   string
	home   *App
	member *App // the owner's execution plane
	router *gin.Engine
}

// relayOwners builds one Home per transport and creates projectID on its
// owner through POST /api/projects. prepare changes an owner's execution
// plane before its router is built.
func relayOwners(t *testing.T, projectID string, prepare ...func(member *App)) []relayOwner {
	t.Helper()
	local := newTestPiper(t, Config{OutputDir: t.TempDir()})
	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	member := newTestMember(t, Config{OutputDir: t.TempDir()})
	for _, fn := range prepare {
		fn(local)
		fn(member)
	}
	localRouter := local.Handler(nil).(*gin.Engine)
	tunnel := startTunnelHome(t, map[string]string{"member-1": "secret"})
	tunnel.enroll(t, member, "member-1", "secret")
	remoteRouter := tunnel.homeRouter(t, home)

	owners := []relayOwner{
		{name: "in-process Local Member", home: local, member: local, router: localRouter},
		{name: "remote Member over the tunnel", home: home, member: member, router: remoteRouter},
	}
	for i, owner := range []string{project.LocalMemberID, "member-1"} {
		if rec := postProject(owners[i].router, projectID, owner); rec.Code != http.StatusCreated {
			t.Fatalf("%s: POST /projects status = %d: %s", owners[i].name, rec.Code, rec.Body.String())
		}
	}
	return owners
}

// The owner's project API is reached through the Home for a Local and a
// remote owner alike: a mutation lands in the owner's repository, a retry
// with the same Idempotency-Key replays the first answer, and a changed
// request under that key answers 409.
func TestProjectAPIRelaysToTheOwnerOverBothTransports(t *testing.T) {
	const projectID = "project-1"
	for _, owner := range relayOwners(t, projectID) {
		t.Run(owner.name, func(t *testing.T) {
			body := `{"yaml":"apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: member-owned\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\\\"echo\\\", \\\"hello\\\"]\n"}`
			post := func(body string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/pipeline-templates", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Idempotency-Key", "pipeline-submit-1")
				rec := httptest.NewRecorder()
				owner.router.ServeHTTP(rec, req)
				return rec
			}
			rec := post(body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST status = %d, want 201: %s", rec.Code, rec.Body.String())
			}
			if retry := post(body); retry.Code != http.StatusCreated || retry.Body.String() != rec.Body.String() {
				t.Fatalf("idempotent retry status=%d body=%s, first=%s", retry.Code, retry.Body.String(), rec.Body.String())
			}
			if conflict := post(strings.Replace(body, "member-owned", "different", 1)); conflict.Code != http.StatusConflict {
				t.Fatalf("changed retry status=%d body=%s", conflict.Code, conflict.Body.String())
			}
			templates, err := owner.member.repos.PipelineTemplate.List(context.Background(), projectID, template.Filter{})
			if err != nil || len(templates.Items) != 1 || templates.Items[0].Name != "member-owned" {
				t.Fatalf("owner templates = %+v, %v; want one member-owned template", templates, err)
			}
			if owner.home != owner.member {
				if homeTemplates, _ := owner.home.repos.PipelineTemplate.List(context.Background(), projectID, template.Filter{}); len(homeTemplates.Items) != 0 {
					t.Fatalf("template leaked into the Home's execution plane: %+v", homeTemplates)
				}
			}
			listRec := httptest.NewRecorder()
			owner.router.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/pipeline-templates", nil))
			if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "member-owned") {
				t.Fatalf("GET status=%d body=%s", listRec.Code, listRec.Body.String())
			}

			// A run artifact streams from the owner's store through the
			// relay.
			ctx := context.Background()
			if err := owner.member.repos.Run.Create(ctx, &run.Run{ID: "run-1", ProjectID: projectID, PipelineName: "p", Status: run.StatusSuccess, StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			want := bytes.Repeat([]byte("artifact-"), 100000)
			if err := owner.member.store.Put(ctx, objectkey.Artifact(projectID, "run-1", "train", "model")+"/w.bin", bytes.NewReader(want), int64(len(want))); err != nil {
				t.Fatal(err)
			}
			artifactRec := httptest.NewRecorder()
			owner.router.ServeHTTP(artifactRec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/run-1/artifacts/train/model/w.bin", nil))
			if artifactRec.Code != http.StatusOK || !bytes.Equal(artifactRec.Body.Bytes(), want) {
				t.Fatalf("artifact status=%d bytes=%d, want %d", artifactRec.Code, artifactRec.Body.Len(), len(want))
			}
			missingRec := httptest.NewRecorder()
			owner.router.ServeHTTP(missingRec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/no-such-run/artifacts/train/model/w.bin", nil))
			if missingRec.Code != http.StatusNotFound {
				t.Fatalf("artifact of an unknown run: status=%d", missingRec.Code)
			}
		})
	}
}

// TestHomeRelayFailsClosedForANewMemberRoute: a route added only to the
// Member project router answers from the owner through the Home, for a
// Local and for a remote owner, with no Home change; request headers such
// as Range and the response's status and headers pass through unchanged.
// A path no Member serves answers 404 from the owner.
func TestHomeRelayFailsClosedForANewMemberRoute(t *testing.T) {
	const projectID = "project-1"
	withFutureRoute := func(p *App) *member {
		router := p.newMemberProjectRouter().(*gin.Engine)
		router.GET("/api/projects/:project_id/future-domain/resource", func(c *gin.Context) {
			projectContext, _ := project.FromContext(c.Request.Context())
			c.JSON(http.StatusOK, gin.H{"served_by": "owner", "project": projectContext.ID})
		})
		// A ranged read: the request's Range reaches the owner and its 206
		// and Content-Range come back unchanged.
		router.GET("/api/projects/:project_id/future-domain/blob", func(c *gin.Context) {
			c.Header("Content-Range", "bytes 2-4/10")
			c.Data(http.StatusPartialContent, "application/octet-stream", []byte(c.GetHeader("Range")))
		})
		return &member{p: p, projectHandler: router, systemHandler: p.newMemberSystemRouter()}
	}

	local := newTestPiper(t, Config{OutputDir: t.TempDir()})
	localImpl := withFutureRoute(local)
	localRouter := homeOf(local).router(nil, controlplane.Routing{Local: membertunnel.NewInProcess(project.LocalHomeID, localImpl, localImpl)})

	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	member := newTestMember(t, Config{OutputDir: t.TempDir()})
	tunnel := startTunnelHome(t, map[string]string{"member-1": "secret"})
	tunnel.enrollImpl(t, withFutureRoute(member), "member-1", "secret")
	remoteRouter := tunnel.homeRouter(t, home)

	for _, tc := range []struct {
		name   string
		router http.Handler
		owner  string
	}{
		{"in-process Local Member", localRouter, project.LocalMemberID},
		{"remote Member over the tunnel", remoteRouter, "member-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := postProject(tc.router, projectID, tc.owner); rec.Code != http.StatusCreated {
				t.Fatalf("POST /projects status = %d: %s", rec.Code, rec.Body.String())
			}
			rec := httptest.NewRecorder()
			tc.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/future-domain/resource", nil))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"served_by":"owner"`) || !strings.Contains(rec.Body.String(), projectID) {
				t.Fatalf("new Member route through the Home: status=%d body=%s", rec.Code, rec.Body.String())
			}
			ranged := httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/future-domain/blob", nil)
			ranged.Header.Set("Range", "bytes=2-4")
			rec = httptest.NewRecorder()
			tc.router.ServeHTTP(rec, ranged)
			if rec.Code != http.StatusPartialContent || rec.Body.String() != "bytes=2-4" || rec.Header().Get("Content-Range") != "bytes 2-4/10" {
				t.Fatalf("ranged read through the Home: status=%d range=%q body=%q", rec.Code, rec.Header().Get("Content-Range"), rec.Body.String())
			}
			rec = httptest.NewRecorder()
			tc.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/no-such-domain", nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("unknown project path: status=%d body=%s", rec.Code, rec.Body.String())
			}
			rec = httptest.NewRecorder()
			tc.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/no-such-project/future-domain/resource", nil))
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "project not found") {
				t.Fatalf("unknown project: status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestHomeRegistersOnlyControlPlaneRoutes lists the Home engine's routes
// against an explicit allowlist: auth and users, the project directory, its
// members and agent tokens, federation (the relay to each Member's system
// routes included), the MCP edge route, health, metrics, the UI. No
// execution-plane handler is mounted on the Home; every other project path
// reaches the owner through the relay, the run API included. The MCP route
// is the Home's own chain (agent-token or session authentication, the
// Origin edge) ending in that same relay.
func TestHomeRegistersOnlyControlPlaneRoutes(t *testing.T) {
	p := newTestPiperWithAuth(t, Config{OutputDir: t.TempDir()}, controlplane.AuthConfig{Factory: builtInAuthFactory})
	engine := homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"}).(*gin.Engine)
	// Exact paths and whole subtrees (a trailing "/").
	allowed := []string{
		"/", "/ui", "/ui/", "/custom/", "/health", "/metrics",
		"/api/capabilities", "/api/auth/", "/api/bootstrap",
		"/api/projects", "/api/projects/:project_id", "/api/projects/:project_id/members", "/api/projects/:project_id/members/",
		"/api/projects/:project_id/agent-tokens", "/api/projects/:project_id/agent-tokens/", "/api/projects/:project_id/mcp",
		"/api/system/users", "/api/system/users/", "/api/system/federation/",
	}
	for _, route := range engine.Routes() {
		ok := false
		for _, entry := range allowed {
			if route.Path == entry || strings.HasSuffix(entry, "/") && strings.HasPrefix(route.Path, entry) {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("Home registers %s %s, which is not a control-plane route", route.Method, route.Path)
		}
	}
	// The Member project router's own routes are not on the Home.
	home := map[string]bool{}
	for _, route := range engine.Routes() {
		home[route.Method+" "+route.Path] = true
	}
	for _, route := range p.newMemberProjectRouter().(*gin.Engine).Routes() {
		if route.Path == "/api/projects/:project_id/mcp" {
			continue // the Home's MCP edge route relays to it
		}
		if home[route.Method+" "+route.Path] {
			t.Errorf("Member route %s %s is mounted on the Home", route.Method, route.Path)
		}
	}
}

// streamStub is a remote Member transport that records the relayed
// request.
type streamStub struct {
	memberclient.Client
	streamCalled bool
	streamPath   string
	streamKey    string
	streamAuth   memberclient.AuthContext
	streamRef    project.ProjectRef
}

func (s *streamStub) ServeProjectHTTP(_ context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	s.streamCalled = true
	s.streamPath = req.URL.Path
	s.streamKey = req.Header.Get("Idempotency-Key")
	s.streamAuth, s.streamRef = auth, ref
	w.Header().Set("X-Relayed-Member", ref.MemberID)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
	return nil
}

// remoteFunc is a membertunnel.Remotes over a transport lookup: a Member
// it returns is connected, any other never_connected.
type remoteFunc func(memberID string) (membertunnel.Transport, bool)

func (f remoteFunc) Client(memberID string) (membertunnel.Transport, bool) { return f(memberID) }

func (f remoteFunc) Connection(memberID string) membertunnel.Connection {
	if _, ok := f(memberID); ok {
		return membertunnel.Connection{State: membertunnel.ConnectionConnected}
	}
	return membertunnel.Connection{State: membertunnel.ConnectionNeverConnected}
}

func stubRemoteHome(t *testing.T, stub *streamStub) http.Handler {
	t.Helper()
	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if err := homeOf(home).directory.Create(context.Background(), &project.Project{ID: "project-1", Name: "Remote", OwnerMemberID: "member-1"}); err != nil {
		t.Fatal(err)
	}
	return homeOf(home).router(nil, controlplane.Routing{HomeID: testHomeID, Remote: remoteFunc(func(memberID string) (membertunnel.Transport, bool) {
		return stub, memberID == "member-1"
	})})
}

// TestHomeRelaysEveryProjectRequestOverTheStream: the JSON API, uploads,
// run artifacts and logs, events and the browser proxies all take the one
// project HTTP stream, with the caller's role and the owner's ref. A
// mutation without an Idempotency-Key gets one; a caller's key is kept.
func TestHomeRelaysEveryProjectRequestOverTheStream(t *testing.T) {
	const projectID = "project-1"
	stub := &streamStub{}
	router := stubRemoteHome(t, stub)

	uploadBody := &bytes.Buffer{}
	mw := multipart.NewWriter(uploadBody)
	_ = mw.WriteField("name", "resnet50")
	fw, _ := mw.CreateFormFile("files", "weights/model.bin")
	_, _ = fw.Write([]byte("payload"))
	_ = mw.Close()
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/uploads", uploadBody)
	uploadReq.Header.Set("Content-Type", mw.FormDataContentType())
	keyed := httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/runs", strings.NewReader(`{}`))
	keyed.Header.Set("Idempotency-Key", "caller-key")

	for _, tc := range []struct {
		req *http.Request
		key string // "" none, "*" a generated one
	}{
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads/resnet50/files/model.bin", nil), ""},
		{uploadReq, "*"},
		{httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/uploads/resnet50", nil), "*"},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/events", nil), ""},
		{httptest.NewRequest(http.MethodGet, "/projects/"+projectID+"/notebooks/demo/proxy/api", nil), ""},
		{httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/pipeline-templates", strings.NewReader(`{}`)), "*"},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/schedules", nil), ""},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/run-1/artifacts/train/model/w.bin", nil), ""},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/run-1/steps/train/logs/stream", nil), ""},
		{keyed, "caller-key"},
	} {
		*stub = streamStub{}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, tc.req)
		label := tc.req.Method + " " + tc.req.URL.Path
		if !stub.streamCalled || stub.streamPath != tc.req.URL.Path || rec.Header().Get("X-Relayed-Member") != "member-1" {
			t.Errorf("%s: stream=%v path=%q, want the stream", label, stub.streamCalled, stub.streamPath)
		}
		if stub.streamAuth.Role != security.ProjectRoleAdmin || stub.streamRef != (project.ProjectRef{HomeID: testHomeID, MemberID: "member-1", ProjectID: projectID}) {
			t.Errorf("%s: auth=%+v ref=%+v", label, stub.streamAuth, stub.streamRef)
		}
		switch tc.key {
		case "":
			if stub.streamKey != "" {
				t.Errorf("%s: a read carried Idempotency-Key %q", label, stub.streamKey)
			}
		case "*":
			if stub.streamKey == "" {
				t.Errorf("%s: a mutation was relayed without an Idempotency-Key", label)
			}
		default:
			if stub.streamKey != tc.key {
				t.Errorf("%s: Idempotency-Key = %q, want the caller's %q", label, stub.streamKey, tc.key)
			}
		}
	}
}

// TestOwnerBoundsRelayedJSONBodies: the Home relays a body up to the blob
// ceiling; the owner's router applies the JSON body limit to a JSON route.
func TestOwnerBoundsRelayedJSONBodies(t *testing.T) {
	const projectID = "project-1"
	for _, owner := range relayOwners(t, projectID) {
		t.Run(owner.name, func(t *testing.T) {
			big := strings.NewReader(`{"x":"` + strings.Repeat("a", int(httpx.MaxRequestBodyBytes)) + `"}`)
			rec := httptest.NewRecorder()
			owner.router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/schedules", big))
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("oversized JSON body: status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestHomeChecksTheMCPEdge: the MCP Origin/Host policy is the Home's, made
// on the request the client sent, before anything is relayed.
func TestHomeChecksTheMCPEdge(t *testing.T) {
	stub := &streamStub{}
	home := newTestHome(t, nil, controlplane.Config{MCPAllowedOrigins: []string{"https://trusted.example.com"}, MCPAllowedHosts: []string{"piper.example.com"}})
	if err := home.directory.Create(context.Background(), &project.Project{ID: "project-1", Name: "Remote", OwnerMemberID: "member-1"}); err != nil {
		t.Fatal(err)
	}
	router := home.router(nil, controlplane.Routing{HomeID: testHomeID, Remote: remoteFunc(func(string) (membertunnel.Transport, bool) { return stub, true })})
	for _, tc := range []struct {
		name, origin, host string
		relayed            bool
	}{
		{"browser from a foreign origin", "https://evil.example.com", "piper.example.com", false},
		{"rebound host", "", "attacker.example.com", false},
		{"allowed browser origin", "https://trusted.example.com", "piper.example.com", true},
		{"non-browser client", "", "piper.example.com", true},
	} {
		*stub = streamStub{}
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if tc.relayed != stub.streamCalled || (!tc.relayed && rec.Code != http.StatusForbidden) {
			t.Errorf("%s: status=%d relayed=%v, want relayed=%v", tc.name, rec.Code, stub.streamCalled, tc.relayed)
		}
	}
}

// memberRequest serves one request on member's project router through its
// in-process Member endpoint, as the Home's relay does, with the role the
// Home signed.
func memberRequest(t *testing.T, member *App, role security.ProjectRole, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	return memberRequestAs(t, member, "user-1", role, req)
}

// memberRequestAs is memberRequest for the given actor.
func memberRequestAs(t *testing.T, member *App, actorID string, role security.ProjectRole, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	ref := project.ProjectRef{HomeID: "home-1", MemberID: project.LocalMemberID, ProjectID: "project-1"}
	if err := member.InProcess("home-1").ServeProjectHTTP(context.Background(), memberclient.AuthContext{ActorID: actorID, Role: role}, ref, rec, req); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestMemberProjectRouterRechecksDelegatedMutationRole(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/pipeline-templates", strings.NewReader(`{"yaml":"metadata:\n  name: forbidden\nspec:\n  steps: []\n"}`))
	req.Header.Set("Content-Type", "application/json")
	if rec := memberRequest(t, member, security.ProjectRoleViewer, req); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	templates, err := member.repos.PipelineTemplate.List(context.Background(), "project-1", template.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(templates.Items) != 0 {
		t.Fatalf("viewer mutation reached repository: %+v", templates)
	}
}

// TestMemberRouterRecordsMutationsByIdempotencyKey: on the Member project
// router a mutation with an Idempotency-Key runs once; a retry replays its
// response, a changed request under the key and a key whose first request
// is still in progress answer 409. The key belongs to the actor who used
// it: another actor gets 409 and never the stored response, while the same
// actor's retry replays under any role that may use the route. Reads and uploads (write-once
// by name) are not recorded.
func TestMemberRouterRecordsMutationsByIdempotencyKey(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir()})
	ctx := context.Background()
	if err := member.CreateProject(ctx, "project-1"); err != nil {
		t.Fatal(err)
	}
	post := func(path, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		return memberRequest(t, member, security.ProjectRoleAdmin, req)
	}
	body := `{"yaml":"apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: recorded\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\"true\"]\n"}`

	first := post("/pipeline-templates", "key-1", body)
	if first.Code != http.StatusCreated || first.Header().Get("Idempotency-Key") != "key-1" {
		t.Fatalf("first: status=%d key=%q body=%s", first.Code, first.Header().Get("Idempotency-Key"), first.Body.String())
	}
	replay := post("/pipeline-templates", "key-1", body)
	if replay.Code != first.Code || replay.Body.String() != first.Body.String() || replay.Header().Get("Content-Type") != first.Header().Get("Content-Type") {
		t.Fatalf("replay: status=%d body=%s, first=%s", replay.Code, replay.Body.String(), first.Body.String())
	}
	if templates, err := member.repos.PipelineTemplate.List(ctx, "project-1", template.Filter{}); err != nil || len(templates.Items) != 1 {
		t.Fatalf("templates after replay = %+v, %v; want one", templates, err)
	}
	if conflict := post("/pipeline-templates", "key-1", strings.Replace(body, "recorded", "changed", 1)); conflict.Code != http.StatusConflict {
		t.Fatalf("changed request under the key: status=%d body=%s", conflict.Code, conflict.Body.String())
	}

	if long := post("/pipeline-templates", strings.Repeat("k", projectclient.MaxIdempotencyKeyLen+1), body); long.Code != http.StatusBadRequest || !strings.Contains(long.Body.String(), "at most 128 characters") {
		t.Fatalf("an over-long key: status=%d body=%s, want 400", long.Code, long.Body.String())
	}
	sameRequest := func(actorID string, role security.ProjectRole) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/pipeline-templates", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "key-1")
		return memberRequestAs(t, member, actorID, role, req)
	}
	if other := sameRequest("user-2", security.ProjectRoleAdmin); other.Code != http.StatusConflict ||
		!strings.Contains(other.Body.String(), "already used for a different request") || strings.Contains(other.Body.String(), "recorded") {
		t.Fatalf("another actor's identical request: status=%d body=%s, want 409 without the stored response", other.Code, other.Body.String())
	}
	if demoted := sameRequest("user-1", security.ProjectRoleMember); demoted.Code != first.Code || demoted.Body.String() != first.Body.String() {
		t.Fatalf("the actor's retry under another role: status=%d body=%s, want the first answer", demoted.Code, demoted.Body.String())
	}

	// A claim whose request has not completed answers 409 to a retry.
	inProgress := &projectclient.Mutation{ProjectID: "project-1", Key: "key-2", CreatedAt: time.Now().UTC(),
		RequestHash: mutationHash(t, "user-1", http.MethodPost, "/api/projects/project-1/schedules", "", []byte(`{}`))}
	retry := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/schedules", strings.NewReader(`{}`))
	retry.Header.Set("Idempotency-Key", "key-2")
	if _, claimed, err := member.repos.ProjectMutation.Claim(ctx, inProgress); err != nil || !claimed {
		t.Fatalf("seed claim: claimed=%v err=%v", claimed, err)
	}
	if rec := memberRequest(t, member, security.ProjectRoleAdmin, retry); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "in progress") {
		t.Fatalf("retry of an in-progress request: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// An upload is write-once by name: a retry with the same key is not
	// replayed but answers the upload's own 409.
	upload := func() *httptest.ResponseRecorder {
		buf := &bytes.Buffer{}
		mw := multipart.NewWriter(buf)
		_ = mw.WriteField("name", "weights")
		fw, _ := mw.CreateFormFile("files", "model.bin")
		_, _ = fw.Write([]byte("payload"))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/uploads", buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Idempotency-Key", "upload-key")
		return memberRequest(t, member, security.ProjectRoleAdmin, req)
	}
	if rec := upload(); rec.Code != http.StatusCreated {
		t.Fatalf("upload: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := upload(); rec.Code != http.StatusConflict {
		t.Fatalf("repeated upload: status=%d body=%s, want the upload's 409", rec.Code, rec.Body.String())
	}
}

// runSubmitter posts one fixed POST /runs under the key "run-key" on
// member's project router and returns the run id; setRecord rewrites that
// key's record in between.
func runSubmitter(t *testing.T, member *App) (submit func(actorID string) string, setRecord func(completed bool, age time.Duration)) {
	t.Helper()
	const body = `{"yaml":"apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: once\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\"true\"]\n"}`
	submit = func(actorID string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/runs", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "run-key")
		rec := memberRequestAs(t, member, actorID, security.ProjectRoleAdmin, req)
		var created run.RunCreatedResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated || created.RunID == "" || rec.Header().Get("Idempotency-Key") != "run-key" {
			t.Fatalf("POST /runs as %s: status=%d headers=%v body=%s", actorID, rec.Code, rec.Header(), rec.Body.String())
		}
		waitRunTerminal(t, member, "project-1", created.RunID, 30*time.Second)
		return created.RunID
	}
	setRecord = func(completed bool, age time.Duration) {
		t.Helper()
		result, err := member.repos.DB().Exec(`UPDATE project_mutations SET completed=?, created_at=? WHERE project_id='project-1' AND idempotency_key='run-key'`, completed, time.Now().UTC().Add(-age))
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := result.RowsAffected(); n != 1 {
			t.Fatalf("records rewritten = %d, want 1", n)
		}
	}
	return submit, setRecord
}

func projectRunIDs(t *testing.T, member *App) map[string]bool {
	t.Helper()
	runs, err := member.repos.Run.List(context.Background(), "project-1", run.RunFilter{})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, r := range runs.Items {
		ids[r.ID] = true
	}
	return ids
}

// TestReclaimedRunSubmitStartsOneRun: a POST /runs whose process died after
// it created the run but before its response was recorded leaves a stale
// claim. The retry runs again under the claim's operation id and answers
// with that same run.
func TestReclaimedRunSubmitStartsOneRun(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	submit, setRecord := runSubmitter(t, member)
	first := submit("user-1")
	setRecord(false, projectclient.StaleClaimWindow+time.Second)
	if again := submit("user-1"); again != first {
		t.Fatalf("the reclaimed submit answered run %s, want %s", again, first)
	}
	if ids := projectRunIDs(t, member); len(ids) != 1 || !ids[first] {
		t.Fatalf("runs = %v, want only %s", ids, first)
	}
	waitRunTerminal(t, member, "project-1", first, 10*time.Second)
}

// TestReclaimedStartsEveryRunOnce: every route that starts runs hands the
// recorded operation id to the run lifecycle, so the retry of an attempt that
// died before its response was recorded answers with the same runs and starts
// no more.
func TestReclaimedStartsEveryRunOnce(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	ctx := context.Background()
	if err := member.CreateProject(ctx, "project-1"); err != nil {
		t.Fatal(err)
	}
	post := func(key, path, body string) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		rec := memberRequest(t, member, security.ProjectRoleAdmin, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	field := func(body []byte, name string) string {
		t.Helper()
		var fields map[string]any
		_ = json.Unmarshal(body, &fields)
		value, _ := fields[name].(string)
		if value == "" {
			t.Fatalf("no %s in %s", name, body)
		}
		return value
	}
	templateID := field(post("template", "/pipeline-templates", recordedRunBody), "id")
	scheduleID := field(post("schedule", "/pipeline-templates/"+templateID+"/deploy", `{"cron":"0 * * * *","enabled":false}`), "id")
	now := time.Now().UTC()
	pipelineYAML := "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: source\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\"true\"]\n"
	if err := member.repos.Run.Create(ctx, &run.Run{ID: "source", ProjectID: "project-1", PipelineName: "source", Status: run.StatusFailed, StartedAt: now, EndedAt: &now, PipelineYAML: pipelineYAML}); err != nil {
		t.Fatal(err)
	}
	if err := member.repos.Step.Upsert(ctx, &run.Step{ProjectID: "project-1", RunID: "source", StepName: "hello", Status: run.StepFailed}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path, body string
		runs       int
	}{
		{"/runs", recordedRunBody, 1},
		{"/runs/source/rerun", "", 1},
		{"/pipeline-templates/" + templateID + "/run", "{}", 1},
		{"/pipeline-templates/" + templateID + "/sweep", `{"experiment":"e","runs":[{"params":{"lr":1}},{"params":{"lr":2}}]}`, 2},
		{"/schedules/" + scheduleID + "/backfill", `{"from":"2026-05-29T10:00:00Z","to":"2026-05-29T12:00:00Z"}`, 3},
	} {
		before := len(projectRunIDs(t, member))
		first := post(tc.path, tc.path, tc.body)
		if started := len(projectRunIDs(t, member)) - before; started != tc.runs {
			t.Errorf("POST %s started %d runs, want %d", tc.path, started, tc.runs)
		}
		if _, err := member.repos.DB().Exec(`UPDATE project_mutations SET completed=?, created_at=? WHERE idempotency_key=?`, false, time.Now().UTC().Add(-projectclient.StaleClaimWindow-time.Second), tc.path); err != nil {
			t.Fatal(err)
		}
		if again := post(tc.path, tc.path, tc.body); !bytes.Equal(again, first) {
			t.Errorf("the reclaimed POST %s answered %s, want %s", tc.path, again, first)
		}
		if started := len(projectRunIDs(t, member)) - before; started != tc.runs {
			t.Errorf("POST %s run again left %d runs, want %d", tc.path, started, tc.runs)
		}
	}
	for id := range projectRunIDs(t, member) {
		waitRunTerminal(t, member, "project-1", id, 10*time.Second)
	}
}

// TestRunStartErrorsAnswerWhatTheyAre: on backfill, rerun and retry what
// the caller did wrong is a 4xx with its text and starts nothing, a backfill
// over the limit included; a store that fails is a 500 without the cause.
func TestRunStartErrorsAnswerWhatTheyAre(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	ctx := context.Background()
	if err := member.CreateProject(ctx, "project-1"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	const pipelineYAML = "apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: source\nspec:\n  steps:\n    - name: hello\n      run:\n        command: [\"true\"]\n"
	if err := member.repos.Run.Create(ctx, &run.Run{ID: "source", ProjectID: "project-1", PipelineName: "source", Status: run.StatusSuccess, StartedAt: now, EndedAt: &now, PipelineYAML: pipelineYAML}); err != nil {
		t.Fatal(err)
	}
	for id, kind := range map[string]string{"cron": schedule.TypeCron, "once": schedule.TypeOnce} {
		if err := member.repos.Schedule.Create(ctx, &schedule.Schedule{ID: id, ProjectID: "project-1", Name: id, PipelineYAML: pipelineYAML, ScheduleType: kind, CronExpr: "* * * * *", NextRunAt: now, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(path, body string, status int, text string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := memberRequest(t, member, security.ProjectRoleAdmin, req)
		if rec.Code != status || !strings.Contains(rec.Body.String(), text) || strings.Contains(rec.Body.String(), "no such table") {
			t.Errorf("POST %s %s: status=%d body=%s, want %d with %q", path, body, rec.Code, rec.Body.String(), status, text)
		}
	}
	const (
		oneTick  = `{"from":"2026-05-29T10:00:00Z","to":"2026-05-29T10:00:00Z"}`
		overBy1  = `{"from":"2026-05-29T00:00:00Z","to":"2026-05-29T16:40:00Z"}` // 1001 minutes
		reversed = `{"from":"2026-05-29T10:00:00Z","to":"2026-05-29T09:00:00Z"}`
	)
	expect("/schedules/cron/backfill", overBy1, http.StatusBadRequest, "more than 1000 runs")
	expect("/schedules/cron/backfill", reversed, http.StatusBadRequest, "valid range")
	expect("/schedules/once/backfill", oneTick, http.StatusBadRequest, "backfill requires a cron schedule")
	expect("/schedules/none/backfill", oneTick, http.StatusNotFound, "schedule not found")
	expect("/runs/none/rerun", "", http.StatusNotFound, "run not found")
	expect("/runs/none/retry", "", http.StatusNotFound, "run not found")
	expect("/runs/source/retry", "", http.StatusConflict, "the run is success: only a failed run can be retried")
	if ids := projectRunIDs(t, member); len(ids) != 1 {
		t.Errorf("refused requests left runs %v, want only the source", ids)
	}

	broken := func(table string, check func()) {
		t.Helper()
		for i, stmt := range []string{"ALTER TABLE " + table + " RENAME TO gone", "ALTER TABLE gone RENAME TO " + table} {
			if _, err := member.repos.DB().Exec(stmt); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				check()
			}
		}
	}
	broken("runs", func() {
		expect("/schedules/cron/backfill", oneTick, http.StatusInternalServerError, "(ref ")
	})
	if _, err := member.repos.DB().Exec("UPDATE runs SET status='failed'"); err != nil {
		t.Fatal(err)
	}
	broken("steps", func() {
		expect("/runs/source/retry", "", http.StatusInternalServerError, "(ref ")
	})
	if r, err := member.repos.Run.Get(ctx, "project-1", "source"); err != nil || r.Status != run.StatusFailed {
		t.Errorf("run after a retry that could not reopen its steps = %+v, %v; want it still failed", r, err)
	}
}

// TestRunSubmitAfterRetentionStartsANewRun: once its record has aged out a
// key is new, so the same request starts another run, for the actor who used
// it before and for any other.
func TestRunSubmitAfterRetentionStartsANewRun(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	submit, setRecord := runSubmitter(t, member)
	ids := []string{submit("user-1")}
	for _, actorID := range []string{"user-1", "user-2"} {
		setRecord(true, projectclient.MutationRetention+time.Minute)
		ids = append(ids, submit(actorID))
	}
	if got := projectRunIDs(t, member); len(got) != 3 || !got[ids[0]] || !got[ids[1]] || !got[ids[2]] {
		t.Fatalf("answers = %v, runs = %v; want three different runs", ids, got)
	}
}

// TestMemberRouterDoesNotRecordMCP: MCP is JSON-RPC, not a recorded REST
// mutation. Its responses (notebook content included) are never stored, so
// a repeated Idempotency-Key replays nothing, for the caller or anyone else.
func TestMemberRouterDoesNotRecordMCP(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir()})
	ctx := context.Background()
	if err := member.CreateProject(ctx, "project-1"); err != nil {
		t.Fatal(err)
	}
	const body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"t"}}}`
	initialize := func() string {
		req := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/mcp", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "mcp-key")
		rec := memberRequest(t, member, security.ProjectRoleViewer, req)
		sessionID := rec.Header().Get("Mcp-Session-Id")
		if rec.Code != http.StatusOK || sessionID == "" {
			t.Fatalf("initialize: status=%d session=%q body=%s", rec.Code, sessionID, rec.Body.String())
		}
		return sessionID
	}
	if first, second := initialize(), initialize(); first == second {
		t.Fatalf("the second initialize replayed the first one's response (session %s)", first)
	}
	probe := &projectclient.Mutation{ProjectID: "project-1", Key: "mcp-key", RequestHash: "probe", CreatedAt: time.Now().UTC()}
	if existing, claimed, err := member.repos.ProjectMutation.Claim(ctx, probe); err != nil || !claimed {
		t.Fatalf("the MCP call left a record: %+v claimed=%v err=%v", existing, claimed, err)
	}

	// The JSON body limit still answers 413.
	big := httptest.NewRequest(http.MethodPost, "/api/projects/project-1/mcp", strings.NewReader(strings.Repeat(" ", int(httpx.MaxRequestBodyBytes)+1)))
	if rec := memberRequest(t, member, security.ProjectRoleViewer, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized MCP body: status=%d body=%s, want 413", rec.Code, rec.Body.String())
	}
}

// mutationHash is the request hash projectclient.RecordMutations records.
func mutationHash(t *testing.T, actor, method, path, query string, body []byte) string {
	t.Helper()
	raw, err := json.Marshal(struct {
		Actor, Method, Path, Query string
		Body                       []byte
	}{actor, method, path, query, body})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// TestRunLogStreamThroughTheHome: the SSE log stream of a run streams from
// the owner through the relay over both transports, frame by frame, and
// ends with the done event once the run has ended.
func TestRunLogStreamThroughTheHome(t *testing.T) {
	const projectID = "project-1"
	for _, owner := range relayOwners(t, projectID) {
		t.Run(owner.name, func(t *testing.T) {
			ctx := context.Background()
			if err := owner.member.repos.Run.Create(ctx, &run.Run{ID: "run-1", ProjectID: projectID, PipelineName: "p", Status: run.StatusSuccess, StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := owner.member.repos.Step.Upsert(ctx, &run.Step{ProjectID: projectID, RunID: "run-1", StepName: "train", Status: run.StepDone, Attempts: 1}); err != nil {
				t.Fatal(err)
			}
			line := workloadlog.Format(workloadlog.Line{Ts: time.Now(), Stream: workloadlog.StreamStdout, Text: "epoch 1"}) + "\n"
			if err := owner.member.store.Put(ctx, objectkey.StepLog(projectID, "run-1", "train", 1), strings.NewReader(line), int64(len(line))); err != nil {
				t.Fatal(err)
			}
			// An unknown run answers 404 before any stream starts.
			missing := httptest.NewRecorder()
			owner.router.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/runs/no-such-run/steps/train/logs/stream", nil))
			if missing.Code != http.StatusNotFound {
				t.Fatalf("log stream of an unknown run: status=%d", missing.Code)
			}

			srv := httptest.NewServer(owner.router)
			defer srv.Close()
			reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/projects/"+projectID+"/runs/run-1/steps/train/logs/stream", nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
				t.Fatalf("log stream status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
			}
			var sawLine, sawID bool
			scanner := bufio.NewScanner(resp.Body)
			for scanner.Scan() {
				line := scanner.Text()
				switch {
				case strings.HasPrefix(line, "id: "):
					sawID = true
				case strings.HasPrefix(line, "data: ") && strings.Contains(line, "epoch 1"):
					sawLine = true
				case line == "event: done":
					if !sawLine || !sawID {
						t.Fatalf("done before the log frame: line=%v id=%v", sawLine, sawID)
					}
					return
				}
			}
			t.Fatalf("log stream ended without done: %v", scanner.Err())
		})
	}
}

// TestProjectEventsStreamThroughTheHome: GET /api/projects/{p}/events
// streams the owner's events of that project only, over both transports.
func TestProjectEventsStreamThroughTheHome(t *testing.T) {
	const projectID = "project-1"
	for _, owner := range relayOwners(t, projectID) {
		t.Run(owner.name, func(t *testing.T) {
			srv := httptest.NewServer(owner.router)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/projects/"+projectID+"/events", nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
				t.Fatalf("events status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
			}
			// The subscription is open once the headers arrive; publish
			// another project's event, an infra event, then this project's.
			owner.member.events.Publish(event.New("other-project", "run.started", map[string]any{"run_id": "other"}))
			owner.member.events.Publish(event.NewInfra("node.down", nil))
			owner.member.events.Publish(event.New(projectID, "run.started", map[string]any{"run_id": "mine"}))
			scanner := bufio.NewScanner(resp.Body)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "data: ") {
					if !strings.Contains(line, `"mine"`) {
						t.Fatalf("project stream delivered a foreign event: %s", line)
					}
					return
				}
			}
			t.Fatalf("no event before the stream ended: %v", fmt.Sprint(scanner.Err()))
		})
	}
}
