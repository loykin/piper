package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/listing"
	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// --- fixtures ---------------------------------------------------------------

const (
	tokenFixture    = "super-secret-jupyter-token-xyz789"
	endpointFixture = "http://127.0.0.1:38888"
	workdirFixture  = "/var/piper/secret-workdir/nb1"
)

type testFixture struct {
	notebooks *fakeNotebookRepo
	execRepo  *fakeExecRepo
	gateway   *fakeGateway
	service   *execution.Service
	handler   *Handler
	router    *gin.Engine
}

func newTestFixture(t *testing.T) *testFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	notebooks := newFakeNotebookRepo()
	execRepo := newFakeExecRepo()
	gw := newFakeGateway()

	now := time.Now().UTC()
	srv := &notebook.NotebookServer{
		ProjectID: "proj-1", Name: "nb1", Status: notebook.StatusRunning,
		Env: "python3.11", Endpoint: endpointFixture, WorkDir: workdirFixture,
		Token: tokenFixture, VolumeID: "vol-1",
		CreatedBy: "user-1", CreatedAt: now, UpdatedAt: now,
	}
	notebooks.put(srv)

	doc := jupyter.EmptyNotebook()
	doc.AppendCodeCell("cell-1", "print('hi')")
	gw.putDoc(srv, "analysis.ipynb", doc)

	gw.putFile(srv, "data.csv", &execution.FileContent{
		Path: "data.csv", MimeType: "text/csv", Format: "text", Content: "a,b\n1,2\n", Size: 8,
	})

	exec := &execution.NotebookExecution{
		ID: "exec-1", ProjectID: "proj-1", NotebookName: "nb1", NotebookPath: "analysis.ipynb",
		ResultPath: ".piper/executions/exec-1/result.ipynb", Kind: execution.KindNotebook,
		Status: execution.StatusSucceeded, RequestedBy: "user-1", ClientID: "rest",
		QueuedAt: now, UpdatedAt: now,
	}
	execRepo.seedExecution(exec)

	resultDoc := jupyter.EmptyNotebook()
	resultDoc.AppendCodeCell("cell-1", "print('hi')")
	gw.putDoc(srv, exec.ResultPath, resultDoc)

	svc := execution.NewService(context.Background(), execution.Deps{
		Repo: execRepo, Notebooks: notebooks, Gateway: gw, Limits: execution.DefaultLimits(),
	})

	h := NewHandler(Deps{Notebooks: notebooks, Executions: svc}, Config{SessionTTL: time.Minute})

	return &testFixture{notebooks: notebooks, execRepo: execRepo, gateway: gw, service: svc, handler: h, router: newTestRouter(h, security.ProjectRoleViewer)}
}

// newTestRouter mounts h on a group that simulates serve.go's real
// project.Require(...) middleware: it injects a project.Context (with the
// given role) and an authenticated identity before dispatch, the same shape
// the real middleware produces.
func newTestRouter(h *Handler, role security.ProjectRole) *gin.Engine {
	r := gin.New()
	rg := r.Group("/api/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: c.Param("project_id"), Role: role})
		ctx = security.WithIdentity(ctx, &security.Identity{ID: "user-1"})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	h.RegisterRoutes(rg)
	return r
}

// --- JSON-RPC request/response helpers --------------------------------------

type rpcReq struct {
	ID     any    `json:"id,omitempty"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type rpcResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type callOpts struct {
	projectID       string
	sessionID       string
	protocolVersion string
}

func doCall(t *testing.T, r *gin.Engine, opts callOpts, req rpcReq) (*httptest.ResponseRecorder, rpcResp) {
	t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "method": req.Method}
	if req.ID != nil {
		body["id"] = req.ID
	}
	if req.Params != nil {
		body["params"] = req.Params
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/api/projects/"+opts.projectID+"/mcp", bytes.NewReader(raw))
	httpReq.Header.Set("Content-Type", "application/json")
	if opts.protocolVersion != "" {
		httpReq.Header.Set("MCP-Protocol-Version", opts.protocolVersion)
	}
	if opts.sessionID != "" {
		httpReq.Header.Set(piperMCP.SessionIDHeader, opts.sessionID)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httpReq)

	var resp rpcResp
	if w.Body.Len() > 0 {
		// A transport-level rejection (RBAC floor, Origin/Host policy,
		// protocol-version negotiation, missing/unknown session) responds
		// with the plain {"error":"..."} REST envelope rather than a
		// JSON-RPC envelope, since it happens before JSON-RPC dispatch even
		// starts — those tests assert on the HTTP status code instead, so a
		// shape mismatch here is expected and not itself a failure.
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
	}
	return w, resp
}

func mustInitialize(t *testing.T, r *gin.Engine, projectID string) (sessionID string, protocolVersion string) {
	t.Helper()
	w, resp := doCall(t, r, callOpts{projectID: projectID, protocolVersion: piperMCP.ProtocolVersion20251125}, rpcReq{
		ID: 1, Method: "initialize",
		Params: map[string]any{"protocolVersion": piperMCP.ProtocolVersion20251125, "clientInfo": map[string]string{"name": "test-client"}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("initialize status = %d, body = %s", w.Code, w.Body.String())
	}
	if resp.Error != nil {
		t.Fatalf("initialize error: %+v", resp.Error)
	}
	sid := w.Header().Get(piperMCP.SessionIDHeader)
	if sid == "" {
		t.Fatal("expected a Mcp-Session-Id response header")
	}
	var result piperMCP.InitializeResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	return sid, result.ProtocolVersion
}

// --- full flow: initialize -> notifications/initialized -> tools/list ->
// tools/call x6 -> resources/templates/list -> resources/read x4 ----------

func TestFullMCPFlow(t *testing.T) {
	fx := newTestFixture(t)
	r := fx.router

	sessionID, protoVersion := mustInitialize(t, r, "proj-1")
	if protoVersion != piperMCP.ProtocolVersion20251125 {
		t.Errorf("protocolVersion = %q", protoVersion)
	}

	opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}

	// notifications/initialized — a notification, no id, expect 202 + empty body.
	notifyReq := httptest.NewRequest(http.MethodPost, "/api/projects/proj-1/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	notifyReq.Header.Set("Content-Type", "application/json")
	notifyReq.Header.Set("MCP-Protocol-Version", piperMCP.ProtocolVersion20251125)
	notifyReq.Header.Set(piperMCP.SessionIDHeader, sessionID)
	notifyW := httptest.NewRecorder()
	r.ServeHTTP(notifyW, notifyReq)
	if notifyW.Code != http.StatusAccepted {
		t.Fatalf("notifications/initialized status = %d", notifyW.Code)
	}
	if notifyW.Body.Len() != 0 {
		t.Errorf("expected empty body for a notification, got %q", notifyW.Body.String())
	}

	// tools/list — the read tools plus the code-running execute/cancel tools.
	var allBodies [][]byte
	w, resp := doCall(t, r, opts, rpcReq{ID: 2, Method: "tools/list"})
	allBodies = append(allBodies, w.Body.Bytes())
	if resp.Error != nil {
		t.Fatalf("tools/list error: %+v", resp.Error)
	}
	var toolsOut struct {
		Tools []piperMCP.ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &toolsOut); err != nil {
		t.Fatal(err)
	}
	readTools := map[string]bool{
		"piper_list_notebook_servers": false,
		"piper_get_notebook_server":   false,
		"piper_list_notebook_files":   false,
		"piper_read_notebook":         false,
		"piper_get_execution":         false,
		"piper_list_executions":       false,
	}
	execTools := map[string]bool{
		"piper_execute_notebook": false,
		"piper_execute_cell":     false,
		"piper_cancel_execution": false,
	}
	started := false
	for _, td := range toolsOut.Tools {
		if td.Name == "piper_start_notebook_server" {
			started = !td.Annotations.ReadOnlyHint && td.Annotations.DestructiveHint != nil && !*td.Annotations.DestructiveHint
		}
		if _, ok := readTools[td.Name]; ok {
			readTools[td.Name] = true
			if !td.Annotations.ReadOnlyHint {
				t.Errorf("tool %q: expected readOnlyHint=true", td.Name)
			}
		}
		if _, ok := execTools[td.Name]; ok {
			execTools[td.Name] = true
			if td.Annotations.ReadOnlyHint || td.Annotations.DestructiveHint == nil || !*td.Annotations.DestructiveHint {
				t.Errorf("tool %q: expected readOnlyHint=false, destructiveHint=true", td.Name)
			}
		}
		if td.Annotations.OpenWorldHint {
			t.Errorf("tool %q: expected openWorldHint=false", td.Name)
		}
	}
	if !started {
		t.Error("piper_start_notebook_server must be there, neither read-only nor destructive")
	}
	if want := len(readTools) + len(execTools) + 1; len(toolsOut.Tools) != want {
		t.Errorf("expected exactly %d tools, got %d", want, len(toolsOut.Tools))
	}
	for _, set := range []map[string]bool{readTools, execTools} {
		for name, found := range set {
			if !found {
				t.Errorf("expected tool %q to be present", name)
			}
		}
	}

	// tools/call for each read tool (the execute tools: TestExecuteTools).
	toolCalls := []struct {
		name string
		args map[string]any
	}{
		{"piper_list_notebook_servers", map[string]any{}},
		{"piper_get_notebook_server", map[string]any{"name": "nb1"}},
		{"piper_list_notebook_files", map[string]any{"name": "nb1"}},
		{"piper_read_notebook", map[string]any{"name": "nb1", "path": "analysis.ipynb"}},
		{"piper_get_execution", map[string]any{"execution_id": "exec-1"}},
		{"piper_list_executions", map[string]any{"name": "nb1"}},
	}
	for i, tc := range toolCalls {
		w, resp := doCall(t, r, opts, rpcReq{ID: 10 + i, Method: "tools/call", Params: map[string]any{"name": tc.name, "arguments": tc.args}})
		allBodies = append(allBodies, w.Body.Bytes())
		if resp.Error != nil {
			t.Fatalf("tools/call %s error: %+v", tc.name, resp.Error)
		}
		var result piperMCP.ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Errorf("tools/call %s: unexpected isError result: %+v", tc.name, result.Content)
		}
		if len(result.StructuredContent) == 0 {
			t.Errorf("tools/call %s: expected structuredContent", tc.name)
		}
	}

	// resources/templates/list — assert the 4 documented URI patterns.
	w, resp = doCall(t, r, opts, rpcReq{ID: 20, Method: "resources/templates/list"})
	allBodies = append(allBodies, w.Body.Bytes())
	if resp.Error != nil {
		t.Fatalf("resources/templates/list error: %+v", resp.Error)
	}
	var templatesOut struct {
		ResourceTemplates []piperMCP.ResourceTemplate `json:"resourceTemplates"`
	}
	if err := json.Unmarshal(resp.Result, &templatesOut); err != nil {
		t.Fatal(err)
	}
	if len(templatesOut.ResourceTemplates) != 4 {
		t.Errorf("expected 4 resource templates, got %d", len(templatesOut.ResourceTemplates))
	}

	// resources/read for one of each of the 4 URI patterns.
	resourceURIs := []string{
		documentURI("proj-1", "nb1", "analysis.ipynb"),
		executionURI("proj-1", "exec-1"),
		executionResultURI("proj-1", "exec-1"),
		fileURI("proj-1", "nb1", "data.csv"),
	}
	for i, uri := range resourceURIs {
		w, resp := doCall(t, r, opts, rpcReq{ID: 30 + i, Method: "resources/read", Params: map[string]any{"uri": uri}})
		allBodies = append(allBodies, w.Body.Bytes())
		if resp.Error != nil {
			t.Fatalf("resources/read %s error: %+v", uri, resp.Error)
		}
		var readOut piperMCP.ReadResourceResult
		if err := json.Unmarshal(resp.Result, &readOut); err != nil {
			t.Fatal(err)
		}
		if len(readOut.Contents) != 1 {
			t.Fatalf("resources/read %s: expected 1 content entry, got %d", uri, len(readOut.Contents))
		}
	}

	// Token/endpoint/work_dir non-leakage: none of the raw response bytes
	// collected above may contain the secret/internal fixture values
	// (design doc §3.1/§4.2/§8.3's core security requirement).
	for _, secret := range []string{tokenFixture, endpointFixture, workdirFixture} {
		for _, b := range allBodies {
			if bytes.Contains(b, []byte(secret)) {
				t.Errorf("response leaked secret/internal value %q: %s", secret, b)
			}
		}
	}
}

// TestDTOsDoNotLeakSecrets is a direct, HTTP-independent check on the DTO
// mapping functions themselves (design doc §17.1: "verify token/endpoint/work_dir are
// absent from the public DTO").
func TestDTOsDoNotLeakSecrets(t *testing.T) {
	srv := &notebook.NotebookServer{
		ProjectID: "proj-1", Name: "nb1", Status: notebook.StatusRunning,
		Endpoint: endpointFixture, WorkDir: workdirFixture, Token: tokenFixture,
	}
	raw, err := json.Marshal(NewNotebookServerPublic(srv))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{tokenFixture, endpointFixture, workdirFixture} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("NotebookServerPublic leaked %q: %s", secret, raw)
		}
	}
	if strings.Contains(string(raw), "\"pid\"") || strings.Contains(string(raw), "\"work_dir\"") || strings.Contains(string(raw), "\"endpoint\"") || strings.Contains(string(raw), "\"token\"") {
		t.Errorf("NotebookServerPublic must not have pid/work_dir/endpoint/token fields at all: %s", raw)
	}
}

// TestResourceReadProjectMismatchRejected proves a resource URI naming a
// different project than the endpoint's own is rejected (design doc §8.3:
// "the project in the URI must match the current endpoint project").
func TestResourceReadProjectMismatchRejected(t *testing.T) {
	fx := newTestFixture(t)
	sessionID, _ := mustInitialize(t, fx.router, "proj-1")
	opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}

	_, resp := doCall(t, fx.router, opts, rpcReq{ID: 1, Method: "resources/read", Params: map[string]any{
		"uri": documentURI("some-other-project", "nb1", "analysis.ipynb"),
	}})
	if resp.Error == nil {
		t.Fatal("expected an error for a cross-project resource URI")
	}
	if resp.Error.Code != piperMCP.CodeInvalidParams {
		t.Errorf("code = %d, want %d", resp.Error.Code, piperMCP.CodeInvalidParams)
	}
}

// TestPathTraversalRejected proves a ".." escape is rejected both as a tool
// argument and inside a resource URI (design doc §7.1/§8.3, mirroring
// WorkspaceReader's own rules via notebook.CleanWorkspacePath).
func TestPathTraversalRejected(t *testing.T) {
	fx := newTestFixture(t)
	sessionID, _ := mustInitialize(t, fx.router, "proj-1")
	opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}

	t.Run("tool argument", func(t *testing.T) {
		_, resp := doCall(t, fx.router, opts, rpcReq{ID: 1, Method: "tools/call", Params: map[string]any{
			"name": "piper_list_notebook_files", "arguments": map[string]any{"name": "nb1", "path": "../../etc"},
		}})
		if resp.Error != nil {
			t.Fatalf("expected a normal (isError) tool result, not a protocol error: %+v", resp.Error)
		}
		var result piperMCP.ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if !result.IsError {
			t.Error("expected isError:true for a path-traversal argument")
		}
	})

	t.Run("resource uri", func(t *testing.T) {
		_, resp := doCall(t, fx.router, opts, rpcReq{ID: 2, Method: "resources/read", Params: map[string]any{
			"uri": documentURI("proj-1", "nb1", "../secrets/x.ipynb"),
		}})
		if resp.Error == nil {
			t.Fatal("expected an error for a path-traversal resource uri")
		}
	})

	t.Run("absolute path tool argument", func(t *testing.T) {
		_, resp := doCall(t, fx.router, opts, rpcReq{ID: 3, Method: "tools/call", Params: map[string]any{
			"name": "piper_read_notebook", "arguments": map[string]any{"name": "nb1", "path": "/etc/passwd"},
		}})
		if resp.Error != nil {
			t.Fatalf("expected a normal (isError) tool result, not a protocol error: %+v", resp.Error)
		}
		var result piperMCP.ToolCallResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			t.Fatal(err)
		}
		if !result.IsError {
			t.Error("expected isError:true for an absolute-path argument")
		}
	})
}

// The Origin/Host check is the Home's edge check (internal/app's
// relayProject); the Member's handler serves whatever the Home relays.
func TestNoOriginAllowedForNonBrowserClient(t *testing.T) {
	fx := newTestFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/api/projects/proj-1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"t"}}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	fx.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (no Origin header should pass), body=%s", w.Code, w.Body.String())
	}
}

// The version is negotiated once: every later request on the session must
// name it, so the other supported version is refused as an unknown one is.
func TestRequestsMustNameTheNegotiatedVersion(t *testing.T) {
	fx := newTestFixture(t)
	negotiated, other := piperMCP.ProtocolVersion20250618, piperMCP.ProtocolVersion20251125
	w, resp := doCall(t, fx.router, callOpts{projectID: "proj-1"}, rpcReq{
		ID: 1, Method: "initialize", Params: map[string]any{"protocolVersion": negotiated, "clientInfo": map[string]string{"name": "t"}},
	})
	sessionID := w.Header().Get(piperMCP.SessionIDHeader)
	if w.Code != http.StatusOK || resp.Error != nil || sessionID == "" {
		t.Fatalf("initialize: status=%d body=%s", w.Code, w.Body.String())
	}
	for _, version := range []string{other, "1999-01-01", ""} {
		if w, _ := doCall(t, fx.router, callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: version}, rpcReq{ID: 2, Method: "tools/list"}); w.Code != http.StatusBadRequest {
			t.Errorf("POST with version %q on a %s session: status=%d, want 400", version, negotiated, w.Code)
		}
		req := httptest.NewRequest(http.MethodDelete, "/api/projects/proj-1/mcp", nil)
		req.Header.Set(piperMCP.SessionIDHeader, sessionID)
		req.Header.Set(piperMCP.ProtocolVersionHeader, version)
		rec := httptest.NewRecorder()
		fx.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("DELETE with version %q on a %s session: status=%d, want 400", version, negotiated, rec.Code)
		}
	}
	if w, resp := doCall(t, fx.router, callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: negotiated}, rpcReq{ID: 3, Method: "tools/list"}); w.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("POST with the negotiated version: status=%d body=%s", w.Code, w.Body.String())
	}
}

// A JSON-RPC batch is refused whole, with or without a session: nothing in
// it runs and an initialize inside it opens no session.
func TestBatchRejected(t *testing.T) {
	fx := newTestFixture(t)
	sessionID, version := mustInitialize(t, fx.router, "proj-1")
	for _, tc := range []struct{ name, sessionID, body string }{
		{"on a session", sessionID, `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`},
		{"initialize", "", `[{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"t"}}}]`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/projects/proj-1/mcp", strings.NewReader(tc.body))
		req.Header.Set(piperMCP.ProtocolVersionHeader, version)
		if tc.sessionID != "" {
			req.Header.Set(piperMCP.SessionIDHeader, tc.sessionID)
		}
		w := httptest.NewRecorder()
		fx.router.ServeHTTP(w, req)
		var resp rpcResp
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error == nil || resp.Error.Code != piperMCP.CodeInvalidRequest || resp.Result != nil {
			t.Errorf("batch %s: status=%d body=%s, want a single Invalid Request error", tc.name, w.Code, w.Body.String())
		}
	}
	if n := fx.handler.sessions.Count(); n != 1 {
		t.Fatalf("sessions after a batched initialize = %d, want the 1 opened before it", n)
	}
}

// TestSessionRequiredAndValidated covers missing/unknown session id
// handling for non-initialize requests.
func TestSessionRequiredAndValidated(t *testing.T) {
	fx := newTestFixture(t)

	t.Run("missing session id", func(t *testing.T) {
		w, _ := doCall(t, fx.router, callOpts{projectID: "proj-1", protocolVersion: piperMCP.ProtocolVersion20251125}, rpcReq{ID: 1, Method: "tools/list"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
	})

	t.Run("unknown session id", func(t *testing.T) {
		w, _ := doCall(t, fx.router, callOpts{projectID: "proj-1", protocolVersion: piperMCP.ProtocolVersion20251125, sessionID: "does-not-exist"}, rpcReq{ID: 1, Method: "tools/list"})
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	})

	t.Run("session id from a different project is rejected", func(t *testing.T) {
		sessionID, _ := mustInitialize(t, fx.router, "proj-1")
		w, _ := doCall(t, fx.router, callOpts{projectID: "proj-2", protocolVersion: piperMCP.ProtocolVersion20251125, sessionID: sessionID}, rpcReq{ID: 1, Method: "tools/list"})
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	})
}

// An initialize answered with a JSON-RPC error opens no session, a missing
// protocolVersion included.
func TestFailedInitializeOpensNoSession(t *testing.T) {
	fx := newTestFixture(t)
	client := map[string]string{"name": "t"}
	for name, params := range map[string]map[string]any{
		"non-string version": {"protocolVersion": 123, "clientInfo": client},
		"missing version":    {"clientInfo": client},
		"null version":       {"protocolVersion": nil, "clientInfo": client},
		"empty version":      {"protocolVersion": "", "clientInfo": client},
	} {
		w, resp := doCall(t, fx.router, callOpts{projectID: "proj-1"}, rpcReq{ID: 1, Method: "initialize", Params: params})
		if w.Code != http.StatusOK || resp.Error == nil || resp.Error.Code != piperMCP.CodeInvalidParams {
			t.Errorf("initialize with a %s: status=%d body=%s, want JSON-RPC error %d", name, w.Code, w.Body.String(), piperMCP.CodeInvalidParams)
		}
		if sid := w.Header().Get(piperMCP.SessionIDHeader); sid != "" || fx.handler.sessions.Count() != 0 {
			t.Errorf("initialize with a %s opened a session: header=%q count=%d", name, sid, fx.handler.sessions.Count())
		}
	}
}

// GET answers 405 with Allow: POST (no standalone SSE stream); DELETE ends
// the caller's own session and answers 404 for any other id.
func TestMCPGetAndDelete(t *testing.T) {
	fx := newTestFixture(t)
	serve := func(r *gin.Engine, method, projectID, sessionID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/projects/"+projectID+"/mcp", nil)
		req.Header.Set(piperMCP.ProtocolVersionHeader, piperMCP.ProtocolVersion20251125)
		if sessionID != "" {
			req.Header.Set(piperMCP.SessionIDHeader, sessionID)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	if w := serve(fx.router, http.MethodGet, "proj-1", ""); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET: status=%d Allow=%q, want 405 and POST", w.Code, w.Header().Get("Allow"))
	}

	sessionID, version := mustInitialize(t, fx.router, "proj-1")
	for _, tc := range []struct {
		name, projectID, sessionID string
		router                     *gin.Engine
	}{
		{"no session id", "proj-1", "", fx.router},
		{"unknown session id", "proj-1", "does-not-exist", fx.router},
		{"another project", "proj-2", sessionID, fx.router},
		{"another identity", "proj-1", sessionID, otherIdentityRouter(fx.handler)},
	} {
		if w := serve(tc.router, http.MethodDelete, tc.projectID, tc.sessionID); w.Code != http.StatusNotFound {
			t.Errorf("DELETE with %s: status=%d, want 404", tc.name, w.Code)
		}
	}
	if w := serve(fx.router, http.MethodDelete, "proj-1", sessionID); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE own session: status=%d body=%s, want 204", w.Code, w.Body.String())
	}
	if w, _ := doCall(t, fx.router, callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: version}, rpcReq{ID: 2, Method: "tools/list"}); w.Code != http.StatusNotFound {
		t.Fatalf("a request on the deleted session: status=%d, want 404", w.Code)
	}
	if w := serve(fx.router, http.MethodDelete, "proj-1", sessionID); w.Code != http.StatusNotFound {
		t.Fatalf("DELETE again: status=%d, want 404", w.Code)
	}
}

// otherIdentityRouter mounts h like newTestRouter, as another user.
func otherIdentityRouter(h *Handler) *gin.Engine {
	r := gin.New()
	h.RegisterRoutes(r.Group("/api/projects/:project_id", func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: c.Param("project_id"), Role: security.ProjectRoleViewer})
		c.Request = c.Request.WithContext(security.WithIdentity(ctx, &security.Identity{ID: "user-2"}))
		c.Next()
	}))
	return r
}

// TestSessionExpiry proves an issued session stops working once its TTL
// elapses.
func TestSessionExpiry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	notebooks := newFakeNotebookRepo()
	execRepo := newFakeExecRepo()
	gw := newFakeGateway()
	svc := execution.NewService(context.Background(), execution.Deps{Repo: execRepo, Notebooks: notebooks, Gateway: gw, Limits: execution.DefaultLimits()})
	h := NewHandler(Deps{Notebooks: notebooks, Executions: svc}, Config{SessionTTL: 5 * time.Millisecond})
	r := newTestRouter(h, security.ProjectRoleViewer)

	sessionID, _ := mustInitialize(t, r, "proj-1")
	time.Sleep(20 * time.Millisecond)
	w, _ := doCall(t, r, callOpts{projectID: "proj-1", protocolVersion: piperMCP.ProtocolVersion20251125, sessionID: sessionID}, rpcReq{ID: 1, Method: "tools/list"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (expired session)", w.Code)
	}
}

// TestGetNotebookServerNotFoundIsModelVisible proves a domain "not found"
// becomes an isError tool result, not a transport failure.
func TestGetNotebookServerNotFoundIsModelVisible(t *testing.T) {
	fx := newTestFixture(t)
	sessionID, _ := mustInitialize(t, fx.router, "proj-1")
	opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}

	_, resp := doCall(t, fx.router, opts, rpcReq{ID: 1, Method: "tools/call", Params: map[string]any{
		"name": "piper_get_notebook_server", "arguments": map[string]any{"name": "does-not-exist"},
	}})
	if resp.Error != nil {
		t.Fatalf("unexpected protocol error: %+v", resp.Error)
	}
	var result piperMCP.ToolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Error("expected isError:true for a not-found notebook server")
	}
}

func callTool(t *testing.T, r *gin.Engine, opts callOpts, id int, name string, args map[string]any) piperMCP.ToolCallResult {
	t.Helper()
	_, resp := doCall(t, r, opts, rpcReq{ID: id, Method: "tools/call", Params: map[string]any{"name": name, "arguments": args}})
	if resp.Error != nil {
		t.Fatalf("tools/call %s protocol error: %+v", name, resp.Error)
	}
	var result piperMCP.ToolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func createdExecution(t *testing.T, result piperMCP.ToolCallResult) execution.NotebookExecutionResponse {
	t.Helper()
	if result.IsError {
		t.Fatalf("unexpected isError result: %+v", result.Content)
	}
	var out struct {
		Execution execution.NotebookExecutionResponse `json:"execution"`
	}
	if err := json.Unmarshal(result.StructuredContent, &out); err != nil {
		t.Fatal(err)
	}
	return out.Execution
}

// Executions are created only through MCP, by a member or above, and land
// under the project's execution policy (approval_required by default).
func TestExecuteTools(t *testing.T) {
	fx := newTestFixture(t)
	member := newTestRouter(fx.handler, security.ProjectRoleMember)
	sessionID, _ := mustInitialize(t, member, "proj-1")
	opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}

	args := map[string]any{"name": "nb1", "path": "analysis.ipynb", "idempotency_key": "k1"}
	first := createdExecution(t, callTool(t, member, opts, 1, "piper_execute_notebook", args))
	if first.Kind != execution.KindNotebook || first.Status != execution.StatusAwaitingApproval || first.ClientID != "test-client" {
		t.Fatalf("execution = %+v, want an awaiting_approval notebook execution from test-client", first)
	}
	if again := createdExecution(t, callTool(t, member, opts, 2, "piper_execute_notebook", args)); again.ID != first.ID {
		t.Fatalf("idempotent retry created %q, want %q", again.ID, first.ID)
	}

	cell := createdExecution(t, callTool(t, member, opts, 3, "piper_execute_cell", map[string]any{"name": "nb1", "path": "analysis.ipynb", "code": "print(1)"}))
	if cell.Kind != execution.KindCell {
		t.Fatalf("cell execution = %+v", cell)
	}

	if res := callTool(t, member, opts, 4, "piper_cancel_execution", map[string]any{"execution_id": first.ID}); res.IsError {
		t.Fatalf("cancel own execution: %+v", res.Content)
	}
	got, err := fx.service.GetExecution(context.Background(), "proj-1", first.ID)
	if err != nil || got.Status != execution.StatusCancelled {
		t.Fatalf("after cancel = %+v, %v; want cancelled", got, err)
	}
}

func TestExecuteToolsRequireMember(t *testing.T) {
	fx := newTestFixture(t)
	sessionID, _ := mustInitialize(t, fx.router, "proj-1") // viewer
	opts := callOpts{projectID: "proj-1", sessionID: sessionID, protocolVersion: piperMCP.ProtocolVersion20251125}

	for i, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"piper_execute_notebook", map[string]any{"name": "nb1", "path": "analysis.ipynb"}},
		{"piper_execute_cell", map[string]any{"name": "nb1", "path": "analysis.ipynb", "code": "print(1)"}},
		{"piper_cancel_execution", map[string]any{"execution_id": "exec-1"}},
	} {
		if res := callTool(t, fx.router, opts, i+1, tc.tool, tc.args); !res.IsError {
			t.Errorf("%s as viewer: want isError", tc.tool)
		}
	}
	list, err := fx.service.ListExecutions(context.Background(), "proj-1", "nb1", listing.Query{})
	if err != nil || list.Total != 1 || len(list.Items) != 1 {
		t.Fatalf("executions = %d (%v), want only the seeded one", list.Total, err)
	}
}
