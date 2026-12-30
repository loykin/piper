package execplane

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/controlplane"
	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// agentHome is a Home with built-in auth (and so agent tokens) in front of
// its Local Member, with projects p1 and p2.
type agentHome struct {
	engine   http.Handler
	provider *auth.Provider
	db       *sql.DB
}

func newAgentHome(t *testing.T) *agentHome {
	t.Helper()
	var provider *auth.Provider
	factory := func(deps controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
		cfg, err := builtInAuthFactory(deps)
		provider, _ = cfg.Authorizer.(*auth.Provider)
		return cfg, err
	}
	p := newTestPiperWithAuth(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}}, controlplane.AuthConfig{Factory: factory})
	for _, id := range []string{"p1", "p2"} {
		if err := p.seedProject(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	return &agentHome{engine: homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"}), provider: provider, db: homeOf(p).db}
}

// agentUser creates a user with the given memberships and returns its id
// and a session access token.
func agentUser(t *testing.T, provider *auth.Provider, name string, systemAdmin bool, roles map[string]security.ProjectRole) (string, string) {
	t.Helper()
	ctx := context.Background()
	user, err := provider.CreateUser(ctx, security.CreateUserInput{Username: name, Password: "password-" + name, SystemAdmin: systemAdmin})
	if err != nil {
		t.Fatal(err)
	}
	for projectID, role := range roles {
		if err := provider.AddMember(ctx, &security.ProjectMember{ProjectID: projectID, UserID: user.ID, Role: role.String()}); err != nil {
			t.Fatal(err)
		}
	}
	login, err := provider.Login(ctx, name, "password-"+name)
	if err != nil {
		t.Fatal(err)
	}
	return user.ID, login.AccessToken
}

func serveBearer(engine http.Handler, method, path, bearer, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

// createAgentToken creates a token over REST as the session bearer and
// returns the 201 body.
func createAgentToken(t *testing.T, engine http.Handler, projectID, session, name string, role security.ProjectRole) auth.AgentTokenCreated {
	t.Helper()
	rec := serveBearer(engine, http.MethodPost, "/api/projects/"+projectID+"/agent-tokens", session,
		`{"name":"`+name+`","role":"`+role.String()+`","expires_in_days":30}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create agent token %s: status=%d body=%s", name, rec.Code, rec.Body.String())
	}
	var created auth.AgentTokenCreated
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	return created
}

// mcpSession is an MCP client of one project's endpoint through engine.
type mcpSession struct {
	engine    http.Handler
	projectID string
	bearer    string
	id        string
	version   string
}

// mcpInitialize runs initialize asking for version and returns the
// response; on 200 the session carries the issued id and negotiated version.
func mcpInitialize(t *testing.T, engine http.Handler, projectID, bearer, version string) (*mcpSession, *httptest.ResponseRecorder) {
	t.Helper()
	rec := serveBearer(engine, http.MethodPost, "/api/projects/"+projectID+"/mcp", bearer,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+version+`","clientInfo":{"name":"agent-test"}}}`, nil)
	s := &mcpSession{engine: engine, projectID: projectID, bearer: bearer, id: rec.Header().Get(piperMCP.SessionIDHeader)}
	if rec.Code == http.StatusOK {
		var resp struct {
			Result piperMCP.InitializeResult `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("initialize response: %v: %s", err, rec.Body.String())
		}
		s.version = resp.Result.ProtocolVersion
	}
	return s, rec
}

func (s *mcpSession) call(method, params string) *httptest.ResponseRecorder {
	return serveBearer(s.engine, http.MethodPost, "/api/projects/"+s.projectID+"/mcp", s.bearer,
		`{"jsonrpc":"2.0","id":2,"method":"`+method+`","params":`+params+`}`,
		map[string]string{piperMCP.SessionIDHeader: s.id, "MCP-Protocol-Version": s.version})
}

// executeCellText calls piper_execute_cell and returns the tool result's
// text.
func (s *mcpSession) executeCellText(t *testing.T) (int, string) {
	t.Helper()
	rec := s.call("tools/call", `{"name":"piper_execute_cell","arguments":{"name":"nb","path":"nb.ipynb","code":"print(1)"}}`)
	if rec.Code != http.StatusOK {
		return rec.Code, rec.Body.String()
	}
	var resp struct {
		Result piperMCP.ToolCallResult `json:"result"`
		Error  *piperMCP.ErrorObject   `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		return rec.Code, resp.Error.Message
	}
	var text []string
	for _, block := range resp.Result.Content {
		text = append(text, block.Text)
	}
	return rec.Code, strings.Join(text, " ")
}

// An agent token opens the MCP endpoint and nothing else: on every other
// route it answers 401, as an invalid session credential does.
func TestAgentTokenAcceptedOnlyOnMCP(t *testing.T) {
	h := newAgentHome(t)
	_, session := agentUser(t, h.provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleAdmin})
	secret := createAgentToken(t, h.engine, "p1", session, "agent", security.ProjectRoleAdmin).Secret

	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/auth/me"},
		{http.MethodGet, "/api/projects"},
		{http.MethodGet, "/api/projects/p1"},
		{http.MethodGet, "/api/projects/p1/runs"},
		{http.MethodGet, "/api/projects/p1/members"},
		{http.MethodGet, "/api/projects/p1/agent-tokens"},
		{http.MethodPost, "/api/projects/p1/agent-tokens"},
		{http.MethodGet, "/projects/p1/notebooks/nb/proxy/"},
		{http.MethodGet, "/api/system/users"},
	} {
		if rec := serveBearer(h.engine, route.method, route.path, secret, "{}", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with an agent token answered %d, want 401: %s", route.method, route.path, rec.Code, rec.Body.String())
		}
	}
	if _, rec := mcpInitialize(t, h.engine, "p1", secret, piperMCP.ProtocolVersion20251125); rec.Code != http.StatusOK {
		t.Fatalf("MCP initialize with an agent token: status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A session keeps working on MCP.
	if _, rec := mcpInitialize(t, h.engine, "p1", session, piperMCP.ProtocolVersion20251125); rec.Code != http.StatusOK {
		t.Fatalf("MCP initialize with a session: status=%d body=%s", rec.Code, rec.Body.String())
	}
	// An unknown agent token is 401 on MCP too.
	if _, rec := mcpInitialize(t, h.engine, "p1", security.AgentTokenPrefix+strings.Repeat("0", 64), piperMCP.ProtocolVersion20251125); rec.Code != http.StatusUnauthorized {
		t.Fatalf("MCP initialize with an unknown agent token: status=%d", rec.Code)
	}
}

// A token works only in its project and at most at its role; the holder's
// membership is read at every call, and revoke, removal, disabling and
// expiry stop it at once, open MCP session or not.
func TestAgentTokenScope(t *testing.T) {
	h := newAgentHome(t)
	ctx := context.Background()
	adminID, session := agentUser(t, h.provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleAdmin, "p2": security.ProjectRoleAdmin})

	viewerToken := createAgentToken(t, h.engine, "p1", session, "reader", security.ProjectRoleViewer)
	memberToken := createAgentToken(t, h.engine, "p1", session, "runner", security.ProjectRoleMember)

	// Another project → 403, though the holder is an admin there.
	if _, rec := mcpInitialize(t, h.engine, "p2", memberToken.Secret, piperMCP.ProtocolVersion20251125); rec.Code != http.StatusForbidden {
		t.Fatalf("p1 token on p2's MCP endpoint: status=%d, want 403: %s", rec.Code, rec.Body.String())
	}

	// A viewer-role token held by an admin cannot run code.
	reader, rec := mcpInitialize(t, h.engine, "p1", viewerToken.Secret, piperMCP.ProtocolVersion20251125)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize: %d %s", rec.Code, rec.Body.String())
	}
	if code, text := reader.executeCellText(t); code != http.StatusOK || !strings.Contains(text, "requires the member role") {
		t.Fatalf("execute_cell with a viewer-role token: %d %q, want the member-role refusal", code, text)
	}

	runner, rec := mcpInitialize(t, h.engine, "p1", memberToken.Secret, piperMCP.ProtocolVersion20251125)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize: %d %s", rec.Code, rec.Body.String())
	}
	if code, text := runner.executeCellText(t); code != http.StatusOK || strings.Contains(text, "requires the member role") {
		t.Fatalf("execute_cell with a member-role token: %d %q, want past the role check", code, text)
	}
	// Demoting the holder lowers the token's role on the open session.
	if err := h.provider.UpdateMember(ctx, &security.ProjectMember{ProjectID: "p1", UserID: adminID, Role: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if code, text := runner.executeCellText(t); code != http.StatusOK || !strings.Contains(text, "requires the member role") {
		t.Fatalf("execute_cell after demotion: %d %q, want the member-role refusal", code, text)
	}
	// Disabling the holder stops the token; enabling restores it.
	setDisabled := func(disabled bool) {
		t.Helper()
		if _, err := h.db.Exec(`UPDATE users SET disabled=? WHERE id=?`, disabled, adminID); err != nil {
			t.Fatal(err)
		}
	}
	setDisabled(true)
	if rec := runner.call("tools/list", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tools/list after the holder was disabled: %d, want 401", rec.Code)
	}
	setDisabled(false)
	if rec := runner.call("tools/list", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("tools/list after re-enabling: %d %s", rec.Code, rec.Body.String())
	}
	// Expiry.
	if _, err := h.db.Exec(`UPDATE agent_tokens SET expires_at=? WHERE id=?`, time.Now().UTC().Add(-time.Minute), memberToken.AgentToken.ID); err != nil {
		t.Fatal(err)
	}
	if rec := runner.call("tools/list", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tools/list with an expired token: %d, want 401", rec.Code)
	}
	// Revoke.
	if rec := serveBearer(h.engine, http.MethodDelete, "/api/projects/p1/agent-tokens/"+viewerToken.AgentToken.ID, session, "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reader.call("tools/list", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tools/list with a revoked token: %d, want 401", rec.Code)
	}
	// Removing the holder from the project deletes their tokens: the next
	// call is unauthenticated.
	other := createAgentToken(t, h.engine, "p2", session, "other", security.ProjectRoleViewer)
	otherSession, rec := mcpInitialize(t, h.engine, "p2", other.Secret, piperMCP.ProtocolVersion20251125)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize p2: %d %s", rec.Code, rec.Body.String())
	}
	if err := h.provider.RemoveMember(ctx, "p2", adminID); err != nil {
		t.Fatal(err)
	}
	if rec := otherSession.call("tools/list", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tools/list after the holder left the project: %d, want 401", rec.Code)
	}
}

// The secret is in the create response and nowhere else; no response
// carries its hash.
func TestAgentTokenSecretNeverInResponses(t *testing.T) {
	h := newAgentHome(t)
	_, session := agentUser(t, h.provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleMember})

	rec := serveBearer(h.engine, http.MethodPost, "/api/projects/p1/agent-tokens", session, `{"name":"agent","role":"viewer"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created auth.AgentTokenCreated
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Secret, security.AgentTokenPrefix) {
		t.Fatalf("created secret %q", created.Secret)
	}
	if d := created.AgentToken.ExpiresAt.Sub(created.AgentToken.CreatedAt); d.Hours() != 90*24 {
		t.Fatalf("default expiry = %v, want 90 days", d)
	}
	sum := sha256.Sum256([]byte(created.Secret))
	hash := hex.EncodeToString(sum[:])
	random := strings.TrimPrefix(created.Secret, security.AgentTokenPrefix)
	if strings.Contains(rec.Body.String(), hash) {
		t.Fatal("the create response carries the token hash")
	}
	if _, init := mcpInitialize(t, h.engine, "p1", created.Secret, piperMCP.ProtocolVersion20251125); init.Code != http.StatusOK || strings.Contains(init.Body.String(), random) {
		t.Fatalf("MCP initialize: %d, or the response carries the secret", init.Code)
	}
	for _, r := range []*httptest.ResponseRecorder{
		serveBearer(h.engine, http.MethodGet, "/api/projects/p1/agent-tokens", session, "", nil),
		serveBearer(h.engine, http.MethodPost, "/api/projects/p1/agent-tokens", session, `{"name":"agent","role":"viewer"}`, nil),
		serveBearer(h.engine, http.MethodDelete, "/api/projects/p1/agent-tokens/"+created.AgentToken.ID, session, "", nil),
		serveBearer(h.engine, http.MethodGet, "/api/projects/p1/agent-tokens", session, "", nil),
	} {
		if body := r.Body.String(); strings.Contains(body, random) || strings.Contains(body, hash) {
			t.Fatalf("a response after create carries the secret or its hash: %d %s", r.Code, body)
		}
	}
}

// A project admin lists and revokes every token in the project; anyone else
// sees and revokes only their own, and another holder's token is not found.
func TestAgentTokenOwnership(t *testing.T) {
	h := newAgentHome(t)
	_, adminSession := agentUser(t, h.provider, "admin", false, map[string]security.ProjectRole{"p1": security.ProjectRoleAdmin})
	viewerID, viewerSession := agentUser(t, h.provider, "viewer", false, map[string]security.ProjectRole{"p1": security.ProjectRoleViewer})
	_, memberSession := agentUser(t, h.provider, "member", false, map[string]security.ProjectRole{"p1": security.ProjectRoleMember})
	_, rootSession := agentUser(t, h.provider, "root", true, nil)

	adminToken := createAgentToken(t, h.engine, "p1", adminSession, "admin-agent", security.ProjectRoleAdmin)
	viewerToken := createAgentToken(t, h.engine, "p1", viewerSession, "viewer-agent", security.ProjectRoleViewer)
	memberToken := createAgentToken(t, h.engine, "p1", memberSession, "member-agent", security.ProjectRoleMember)
	if viewerToken.AgentToken.UserID != viewerID || viewerToken.AgentToken.Username != "viewer" {
		t.Fatalf("holder = %+v", viewerToken.AgentToken)
	}

	// Role cap and membership at create.
	if rec := serveBearer(h.engine, http.MethodPost, "/api/projects/p1/agent-tokens", viewerSession, `{"name":"x","role":"member"}`, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer creating a member token: %d, want 403", rec.Code)
	}
	if rec := serveBearer(h.engine, http.MethodPost, "/api/projects/p1/agent-tokens", rootSession, `{"name":"x","role":"viewer"}`, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "member") {
		t.Fatalf("system admin without membership: %d %s, want 403 naming membership", rec.Code, rec.Body.String())
	}
	if rec := serveBearer(h.engine, http.MethodPost, "/api/projects/p1/agent-tokens", viewerSession, `{"name":"viewer-agent","role":"viewer"}`, nil); rec.Code != http.StatusConflict {
		t.Fatalf("repeated name: %d, want 409", rec.Code)
	}
	for _, body := range []string{`{"name":"x","role":"viewer","expires_in_days":0}`, `{"name":"x","role":"viewer","expires_in_days":366}`, `{"name":"x","role":"owner"}`, `{"role":"viewer"}`} {
		if rec := serveBearer(h.engine, http.MethodPost, "/api/projects/p1/agent-tokens", viewerSession, body, nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("create %s: %d, want 400", body, rec.Code)
		}
	}

	list := func(session string) []string {
		t.Helper()
		rec := serveBearer(h.engine, http.MethodGet, "/api/projects/p1/agent-tokens", session, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		var tokens []auth.AgentTokenResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil {
			t.Fatal(err)
		}
		names := make([]string, len(tokens))
		for i, token := range tokens {
			names[i] = token.Name
		}
		return names
	}
	if got := strings.Join(list(adminSession), ","); got != "member-agent,viewer-agent,admin-agent" {
		t.Fatalf("admin's list = %s, want every token, newest first", got)
	}
	if got := strings.Join(list(viewerSession), ","); got != "viewer-agent" {
		t.Fatalf("viewer's list = %s, want only their own", got)
	}

	revoke := func(session, id string) int {
		return serveBearer(h.engine, http.MethodDelete, "/api/projects/p1/agent-tokens/"+id, session, "", nil).Code
	}
	if code := revoke(viewerSession, memberToken.AgentToken.ID); code != http.StatusNotFound {
		t.Fatalf("viewer revoking another holder's token: %d, want 404", code)
	}
	if code := revoke(memberSession, adminToken.AgentToken.ID); code != http.StatusNotFound {
		t.Fatalf("member revoking an admin's token: %d, want 404", code)
	}
	if code := revoke(viewerSession, viewerToken.AgentToken.ID); code != http.StatusNoContent {
		t.Fatalf("holder revoking their own token: %d, want 204", code)
	}
	if code := revoke(adminSession, memberToken.AgentToken.ID); code != http.StatusNoContent {
		t.Fatalf("admin revoking another holder's token: %d, want 204", code)
	}
	if got := strings.Join(list(adminSession), ","); got != "admin-agent" {
		t.Fatalf("admin's list after revokes = %s", got)
	}
}

// initialize negotiates the protocol version through the Home: both
// supported versions are answered as asked, an unsupported one with the
// newest; later requests must name the negotiated version.
func TestMCPProtocolNegotiationThroughHome(t *testing.T) {
	h := newAgentHome(t)
	_, session := agentUser(t, h.provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleViewer})
	secret := createAgentToken(t, h.engine, "p1", session, "agent", security.ProjectRoleViewer).Secret
	for requested, want := range map[string]string{
		piperMCP.ProtocolVersion20250618: piperMCP.ProtocolVersion20250618,
		piperMCP.ProtocolVersion20251125: piperMCP.ProtocolVersion20251125,
		"2024-11-05":                     piperMCP.ProtocolVersion20251125,
	} {
		s, rec := mcpInitialize(t, h.engine, "p1", secret, requested)
		if rec.Code != http.StatusOK || s.version != want {
			t.Fatalf("initialize %s: %d version %q, want %q: %s", requested, rec.Code, s.version, want, rec.Body.String())
		}
		if rec := s.call("tools/list", `{}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "piper_execute_cell") {
			t.Fatalf("tools/list at %s: %d %s", s.version, rec.Code, rec.Body.String())
		}
		for _, other := range []string{piperMCP.ProtocolVersion20250618, piperMCP.ProtocolVersion20251125, "2024-11-05"} {
			if other == want {
				continue
			}
			s.version = other
			if rec := s.call("tools/list", `{}`); rec.Code != http.StatusBadRequest {
				t.Fatalf("tools/list with header %s on a %s session: %d, want 400", other, want, rec.Code)
			}
		}
	}
}

// An MCP call with an agent token reaches a remote Member over the tunnel:
// the Home verifies the token and signs the delegation; the Member never
// sees the token, and its session is bound to the holder.
func TestAgentTokenMCPThroughRemoteMember(t *testing.T) {
	const memberID = "member-1"
	ctx := context.Background()
	var provider *auth.Provider
	factory := func(deps controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
		cfg, err := builtInAuthFactory(deps)
		provider, _ = cfg.Authorizer.(*auth.Provider)
		return cfg, err
	}
	home := newTestPiperWithAuth(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}}, controlplane.AuthConfig{Factory: factory})
	member := newTestMember(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := member.CreateProject(ctx, "remote"); err != nil {
		t.Fatal(err)
	}
	if err := homeOf(home).directory.Create(ctx, &project.Project{ID: "remote", Name: "remote", OwnerMemberID: memberID}); err != nil {
		t.Fatal(err)
	}
	tunnel := startTunnelHome(t, map[string]string{memberID: "secret"})
	tunnel.enroll(t, member, memberID, "secret")
	engine := tunnel.homeRouter(t, home)

	_, session := agentUser(t, provider, "alice", false, map[string]security.ProjectRole{"remote": security.ProjectRoleMember})
	created := createAgentToken(t, engine, "remote", session, "agent", security.ProjectRoleMember)

	s, rec := mcpInitialize(t, engine, "remote", created.Secret, piperMCP.ProtocolVersion20250618)
	if rec.Code != http.StatusOK || s.id == "" || s.version != piperMCP.ProtocolVersion20250618 {
		t.Fatalf("initialize through the tunnel: %d session=%q version=%q: %s", rec.Code, s.id, s.version, rec.Body.String())
	}
	if rec := s.call("tools/list", `{}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "piper_list_notebook_servers") {
		t.Fatalf("tools/list through the tunnel: %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.call("tools/call", `{"name":"piper_list_runs","arguments":{}}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"runs":[]`) {
		t.Fatalf("list_runs through the tunnel: %d %s", rec.Code, rec.Body.String())
	}
	if code, text := s.executeCellText(t); code != http.StatusOK || strings.Contains(text, "requires the member role") {
		t.Fatalf("execute_cell through the tunnel: %d %q, want past the role check", code, text)
	}
	// The Member's session is bound to the holder: the holder's session
	// credential may continue it, another user may not.
	sameHolder := *s
	sameHolder.bearer = session
	if rec := sameHolder.call("tools/list", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("holder's session credential on the agent's MCP session: %d %s", rec.Code, rec.Body.String())
	}
	_, otherSession := agentUser(t, provider, "bob", false, map[string]security.ProjectRole{"remote": security.ProjectRoleMember})
	other := *s
	other.bearer = otherSession
	if rec := other.call("tools/list", `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("another user on the agent's MCP session: %d, want 404", rec.Code)
	}
	if rec := serveBearer(engine, http.MethodDelete, "/api/projects/remote/agent-tokens/"+created.AgentToken.ID, session, "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.call("tools/list", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tools/list after revoke: %d, want 401", rec.Code)
	}
}

// /api/capabilities reports agent tokens when the auth composition issues
// them (built-in auth) and not in trusted mode, where the token routes are
// not registered.
func TestCapabilitiesReportAgentTokens(t *testing.T) {
	capabilities := func(engine http.Handler) controlplane.CapabilitiesResponse {
		t.Helper()
		rec := serveBearer(engine, http.MethodGet, "/api/capabilities", "", "", nil)
		var out controlplane.CapabilitiesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if !capabilities(newAgentHome(t).engine).AgentTokens {
		t.Error("built-in auth: agent_tokens = false")
	}
	trusted := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	engine := homeOf(trusted).router(nil, controlplane.Routing{})
	if capabilities(engine).AgentTokens {
		t.Error("trusted mode: agent_tokens = true")
	}
	if rec := serveBearer(engine, http.MethodGet, "/api/projects/default/agent-tokens", "", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("trusted mode: GET agent-tokens answered %d, want 404", rec.Code)
	}
}

// The MCP endpoint has exactly one public path, /api/projects/{p}/mcp,
// where the Home's edge check runs: a foreign Origin or a rebound Host is
// refused, and a browser on an allowed origin gets its preflight answered
// and CORS headers on the response. /projects/{p}/mcp is not an MCP path:
// it answers 404 for every request, an attacking one included. Checked on
// a Home with built-in auth (session credential) and on a trusted Home.
func TestMCPHasOnePublicPathBehindTheEdge(t *testing.T) {
	const (
		host    = "piper.example.com"
		allowed = "https://agent.example.com"
		evil    = "https://evil.example.com"
	)
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"edge-test"}}}`
	for _, mode := range []string{"built-in auth", "trusted"} {
		t.Run(mode, func(t *testing.T) {
			var provider *auth.Provider
			var authCfg controlplane.AuthConfig
			if mode == "built-in auth" {
				authCfg.Factory = func(deps controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
					cfg, err := builtInAuthFactory(deps)
					provider, _ = cfg.Authorizer.(*auth.Provider)
					return cfg, err
				}
			}
			p := newTestMember(t, Config{OutputDir: t.TempDir()})
			newTestHome(t, p, controlplane.Config{Auth: authCfg, MCPAllowedOrigins: []string{allowed}, MCPAllowedHosts: []string{host}})
			if err := p.seedProject(context.Background(), "p1"); err != nil {
				t.Fatal(err)
			}
			engine := homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"})
			var session string
			if provider != nil {
				_, session = agentUser(t, provider, "alice", false, map[string]security.ProjectRole{"p1": security.ProjectRoleMember})
			}
			serve := func(method, path, reqHost string, headers map[string]string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, path, strings.NewReader(initialize))
				req.Host = reqHost
				req.Header.Set("Content-Type", "application/json")
				if session != "" && method != http.MethodOptions {
					req.Header.Set("Authorization", "Bearer "+session)
				}
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				return rec
			}

			for _, tc := range []struct {
				name, host string
				headers    map[string]string
			}{
				{"a foreign Origin", host, map[string]string{"Origin": evil}},
				{"a rebound Host", "rebind.attacker.example", nil},
				{"a rebound Host and a foreign Origin", "rebind.attacker.example", map[string]string{"Origin": evil}},
				{"no Origin", host, nil},
				{"the allowed Origin", host, map[string]string{"Origin": allowed}},
			} {
				attack := tc.host != host || tc.headers["Origin"] == evil
				rec := serve(http.MethodPost, "/api/projects/p1/mcp", tc.host, tc.headers)
				switch {
				case attack && rec.Code != http.StatusForbidden:
					t.Errorf("/api/projects/p1/mcp with %s: %d, want 403: %s", tc.name, rec.Code, rec.Body.String())
				case !attack && (rec.Code != http.StatusOK || rec.Header().Get(piperMCP.SessionIDHeader) == ""):
					t.Errorf("/api/projects/p1/mcp with %s: %d, want 200 and a session: %s", tc.name, rec.Code, rec.Body.String())
				}
				if rec := serve(http.MethodPost, "/projects/p1/mcp", tc.host, tc.headers); rec.Code != http.StatusNotFound {
					t.Errorf("/projects/p1/mcp with %s: %d, want 404: %s", tc.name, rec.Code, rec.Body.String())
				}
			}

			// CORS for an allowed browser origin: the preflight (no
			// credential) is answered at the edge; the response names the
			// origin and exposes the session header.
			preflight := map[string]string{"Origin": allowed, "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization, content-type, mcp-protocol-version"}
			rec := serve(http.MethodOptions, "/api/projects/p1/mcp", host, preflight)
			if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != allowed ||
				!strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "POST") ||
				!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") ||
				rec.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Errorf("preflight from the allowed origin: %d %v", rec.Code, rec.Header())
			}
			preflight["Origin"] = evil
			if rec := serve(http.MethodOptions, "/api/projects/p1/mcp", host, preflight); rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("preflight from a foreign origin: %d %v, want 403 without CORS headers", rec.Code, rec.Header())
			}
			rec = serve(http.MethodPost, "/api/projects/p1/mcp", host, map[string]string{"Origin": allowed})
			if rec.Header().Get("Access-Control-Allow-Origin") != allowed || rec.Header().Get("Access-Control-Expose-Headers") != piperMCP.SessionIDHeader {
				t.Errorf("POST from the allowed origin: CORS headers %v", rec.Header())
			}
			if rec := serve(http.MethodPost, "/api/projects/p1/mcp", host, nil); rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("POST with no Origin carries Access-Control-Allow-Origin %q", rec.Header().Get("Access-Control-Allow-Origin"))
			}
			if rec := serve(http.MethodGet, "/api/projects/p1/mcp", host, nil); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
				t.Errorf("GET: %d Allow=%q, want 405 and POST", rec.Code, rec.Header().Get("Allow"))
			}
		})
	}
}
