package app

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/template"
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
// owner through POST /api/projects.
func relayOwners(t *testing.T, projectID string) []relayOwner {
	t.Helper()
	local := newTestPiper(t, Config{OutputDir: t.TempDir()})
	localRouter := local.newRouter(nil, homeRouting{}).(*gin.Engine)

	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), ExecutionOnly: true})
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
			if err != nil || len(templates) != 1 || templates[0].Name != "member-owned" {
				t.Fatalf("owner templates = %+v, %v; want one member-owned template", templates, err)
			}
			if owner.home != owner.member {
				if homeTemplates, _ := owner.home.repos.PipelineTemplate.List(context.Background(), projectID, template.Filter{}); len(homeTemplates) != 0 {
					t.Fatalf("template leaked into the Home's execution plane: %+v", homeTemplates)
				}
			}
			listRec := httptest.NewRecorder()
			owner.router.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/pipeline-templates", nil))
			if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "member-owned") {
				t.Fatalf("GET status=%d body=%s", listRec.Code, listRec.Body.String())
			}

			// A run artifact streams from the owner's store through the
			// Home's run API (the typed Member RPC's ServeArtifact).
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
// Local and for a remote owner, with no Home change. A path no Member
// serves answers 404 from the owner.
func TestHomeRelayFailsClosedForANewMemberRoute(t *testing.T) {
	const projectID = "project-1"
	withFutureRoute := func(p *App) *localMemberClient {
		router := p.newMemberProjectRouter().(*gin.Engine)
		router.GET("/projects/:project_id/future-domain/resource", func(c *gin.Context) {
			projectContext, _ := project.FromContext(c.Request.Context())
			c.JSON(http.StatusOK, gin.H{"served_by": "owner", "project": projectContext.ID})
		})
		return &localMemberClient{p: p, projectHandler: router}
	}

	local := newTestPiper(t, Config{OutputDir: t.TempDir()})
	localImpl := withFutureRoute(local)
	localRouter := local.newRouter(nil, homeRouting{local: membertunnel.NewInProcess(project.LocalHomeID, localImpl, localImpl)})

	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	member := newTestPiper(t, Config{OutputDir: t.TempDir(), ExecutionOnly: true})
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
// against an explicit allowlist: auth and users, the project directory and
// its members, federation, system settings, health, metrics, the UI. No
// execution-plane handler is mounted on the Home; every other project path
// reaches the owner through the relay. The run API is the one exception
// until S6d moves it to the Member router: on the Home it is the typed
// Member RPC, not an execution handler. The system settings, storage
// settings and system credentials move behind the Member boundary in S6e.
func TestHomeRegistersOnlyControlPlaneRoutes(t *testing.T) {
	p := newTestPiper(t, Config{
		OutputDir: t.TempDir(),
		Auth:      AuthConfig{Factory: builtInAuthFactory},
	})
	engine := p.newRouter(nil, homeRouting{homeID: "home-test"}).(*gin.Engine)
	// Exact paths and whole subtrees (a trailing "/").
	allowed := []string{
		"/", "/ui", "/ui/", "/custom/", "/health", "/metrics",
		"/api/capabilities", "/api/auth/", "/api/bootstrap",
		"/api/projects", "/api/projects/:project_id", "/api/projects/:project_id/members", "/api/projects/:project_id/members/",
		"/api/system/users", "/api/system/users/", "/api/system/federation/",
		// S6e: Member-scoped system routes.
		"/api/system/settings", "/api/system/storage/", "/api/system/credentials", "/api/system/credentials/",
		// S6d: the run domain moves to the Member router.
		"/api/projects/:project_id/runs", "/api/projects/:project_id/runs/", "/api/projects/:project_id/experiments", "/api/projects/:project_id/stats/capabilities",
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
		if route.Path == "/projects/:project_id/runs/:id/artifacts/*path" {
			continue // the Home's run API has the same path until S6d
		}
		for _, path := range []string{"/api" + route.Path, route.Path} {
			if home[route.Method+" "+path] {
				t.Errorf("Member route %s %s is mounted on the Home", route.Method, path)
			}
		}
	}
}

// streamStub is a remote Member transport that records which relay a
// request took.
type streamStub struct {
	memberclient.Client
	streamCalled bool
	streamPath   string
	streamAuth   memberclient.AuthContext
	streamRef    project.ProjectRef
	doCalled     bool
	doPath       string
}

func (s *streamStub) DoProjectRequest(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, req projectclient.Request) (projectclient.Response, error) {
	s.doCalled = true
	s.doPath = req.Path
	return projectclient.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: []byte(`{"remote":true}`)}, nil
}

func (s *streamStub) ServeProjectHTTP(_ context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	s.streamCalled = true
	s.streamPath = req.URL.Path
	s.streamAuth, s.streamRef = auth, ref
	w.Header().Set("X-Relayed-Member", ref.MemberID)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
	return nil
}

func stubRemoteHome(t *testing.T, stub *streamStub) http.Handler {
	t.Helper()
	home := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if err := home.control.Directory.Create(context.Background(), &project.Project{ID: "project-1", Name: "Remote", OwnerMemberID: "member-1"}); err != nil {
		t.Fatal(err)
	}
	return home.newRouter(nil, homeRouting{homeID: testHomeID, remote: func(memberID string) (membertunnel.Transport, bool) {
		return stub, memberID == "member-1"
	}})
}

// Uploads, events and the browser proxies ride the project HTTP stream;
// the rest of the JSON API takes the buffered, idempotent relay.
func TestHomeRelayChoosesTheStreamForUploadsEventsAndProxies(t *testing.T) {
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

	for _, tc := range []struct {
		req      *http.Request
		streamed bool
	}{
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads/resnet50/files/model.bin", nil), true},
		{uploadReq, true},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/uploads/resnet50", nil), true},
		{httptest.NewRequest(http.MethodDelete, "/api/projects/"+projectID+"/uploads/resnet50", nil), true},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/events", nil), true},
		{httptest.NewRequest(http.MethodGet, "/projects/"+projectID+"/notebooks/demo/proxy/api", nil), true},
		{httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/pipeline-templates", strings.NewReader(`{}`)), false},
		{httptest.NewRequest(http.MethodGet, "/api/projects/"+projectID+"/schedules", nil), false},
	} {
		*stub = streamStub{}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, tc.req)
		label := tc.req.Method + " " + tc.req.URL.Path
		if tc.streamed {
			if !stub.streamCalled || stub.doCalled || stub.streamPath != tc.req.URL.Path || rec.Header().Get("X-Relayed-Member") != "member-1" {
				t.Errorf("%s: stream=%v do=%v path=%q, want the stream", label, stub.streamCalled, stub.doCalled, stub.streamPath)
			}
			if stub.streamAuth.Role != security.ProjectRoleAdmin || stub.streamRef != (project.ProjectRef{HomeID: testHomeID, MemberID: "member-1", ProjectID: projectID}) {
				t.Errorf("%s: auth=%+v ref=%+v", label, stub.streamAuth, stub.streamRef)
			}
			continue
		}
		if !stub.doCalled || stub.streamCalled || stub.doPath != strings.TrimPrefix(tc.req.URL.Path, "/api/projects/"+projectID) {
			t.Errorf("%s: do=%v stream=%v path=%q, want the buffered relay", label, stub.doCalled, stub.streamCalled, stub.doPath)
		}
	}
}

// TestHomeRelayBoundsBufferedBodies: the buffered relay reads at most the
// JSON body limit; the owner's router applies each route's own limit.
func TestHomeRelayBoundsBufferedBodies(t *testing.T) {
	stub := &streamStub{}
	router := stubRemoteHome(t, stub)
	big := strings.NewReader(`{"x":"` + strings.Repeat("a", int(maxRequestBodyBytes)) + `"}`)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/projects/project-1/schedules", big))
	if rec.Code != http.StatusRequestEntityTooLarge || stub.doCalled {
		t.Fatalf("oversized buffered body: status=%d relayed=%v", rec.Code, stub.doCalled)
	}
}

// TestHomeChecksTheMCPEdge: the MCP Origin/Host policy is the Home's, made
// on the request the client sent, before anything is relayed.
func TestHomeChecksTheMCPEdge(t *testing.T) {
	stub := &streamStub{}
	home := newTestPiper(t, Config{OutputDir: t.TempDir(), MCP: MCPConfig{AllowedOrigins: []string{"https://trusted.example.com"}, AllowedHosts: []string{"piper.example.com"}}})
	if err := home.control.Directory.Create(context.Background(), &project.Project{ID: "project-1", Name: "Remote", OwnerMemberID: "member-1"}); err != nil {
		t.Fatal(err)
	}
	router := home.newRouter(nil, homeRouting{homeID: testHomeID, remote: func(string) (membertunnel.Transport, bool) { return stub, true }})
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
		if tc.relayed != stub.doCalled || (!tc.relayed && rec.Code != http.StatusForbidden) {
			t.Errorf("%s: status=%d relayed=%v, want relayed=%v", tc.name, rec.Code, stub.doCalled, tc.relayed)
		}
	}
}

func TestMemberProjectRouterRechecksDelegatedMutationRole(t *testing.T) {
	member := newTestPiper(t, Config{OutputDir: t.TempDir()})
	if err := member.CreateProject(context.Background(), "project-1"); err != nil {
		t.Fatal(err)
	}
	response, err := member.localTransport("home-1").DoProjectRequest(context.Background(),
		memberclient.AuthContext{ActorID: "viewer-1", Role: security.ProjectRoleViewer},
		project.ProjectRef{HomeID: "home-1", MemberID: project.LocalMemberID, ProjectID: "project-1"},
		projectclient.Request{
			Method: http.MethodPost,
			Path:   "/pipeline-templates",
			Header: http.Header{"Content-Type": []string{"application/json"}},
			Body:   []byte(`{"yaml":"metadata:\n  name: forbidden\nspec:\n  steps: []\n"}`),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", response.Status, response.Body)
	}
	templates, err := member.repos.PipelineTemplate.List(context.Background(), "project-1", template.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(templates) != 0 {
		t.Fatalf("viewer mutation reached repository: %+v", templates)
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
