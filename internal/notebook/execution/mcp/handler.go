package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/loykin/piper/internal/httpx"

	"github.com/gin-gonic/gin"

	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// ServerName/ServerVersion identify Piper in the MCP "initialize" handshake.
const (
	ServerName    = "piper"
	ServerVersion = "phase2"
)

// instructions tell a client that has never seen Piper how the tools go
// together. Only fixed text belongs here: what people and agents write, such
// as descriptions, is data that the tools answer.
const instructions = `Piper runs pipelines, compares their runs and hosts Jupyter notebook servers.

To run an experiment:
1. Find a template: piper_list_pipeline_templates, then piper_get_pipeline_template for its YAML and parameters. To change more than parameters, save a new version with piper_save_pipeline_template, whose description says how a step gets parameters and records metrics.
2. Ask for the runs with piper_start_runs, all of a comparison in one call under one experiment name.
3. If the answer is awaiting_approval, a project admin has to approve it on the project's Agent Access page. Tell the user so. You cannot approve it.
4. Follow with piper_get_run_request until it is started, then piper_list_runs with the experiment.
5. Compare the parameters and metrics in piper_list_runs. Metrics follow a few seconds after a run ends, so read again when a run has none yet. For a failed run read piper_get_run and piper_read_step_log; for its files piper_list_run_artifacts, piper_read_run_artifact and piper_read_run_table.
6. Leave the comparison for people with piper_save_experiment_charts.

Notebook code runs with piper_execute_notebook or piper_execute_cell on a running server; piper_start_notebook_server starts a stopped one. It follows the same approval.

Nothing is pushed to you. Read again after about 10 seconds for something short, and every minute for a training run or an approval; when an approval takes longer than a few minutes, stop and let the user come back to you.

Not possible here: approving, changing or deleting a template version, deploying a service, schedules, credentials, creating a notebook server, seeing pictures, project settings. People do these in the Piper UI.`

// Deps are Handler's constructor dependencies — the same two capabilities
// internal/notebook.Handler and internal/notebook/execution.Handler each already
// expose separately; this package depends on both directly rather than
// inventing a third service layer, the same dependency direction the
// existing REST handlers use (design doc §4.1).
type Deps struct {
	// Notebooks lists/gets notebook servers for piper_list_notebook_servers
	// / piper_get_notebook_server — internal/notebook.Handler's own
	// listNotebooks/getNotebook read this same repository directly, so
	// doing the same here isn't a boundary violation: there is no separate
	// "notebook server service" layer in this codebase to go through
	// instead.
	Notebooks notebook.Repository
	// Executions is the Phase 1 domain service every other Phase 2 tool and
	// resource goes through — never bypassed in favor of
	// execution.Repository or execution.NotebookGateway directly.
	Executions *execution.Service
	// Start starts a stopped notebook server and does nothing to a running one.
	Start func(ctx context.Context, projectID, name string) error
	// Tools are the tools of other domains in the project's one MCP server,
	// built for one authorized request of an MCP client; nil for none.
	Tools func(r *http.Request, clientID string) map[string]piperMCP.Tool
}

// Config configures the MCP transport surface (design doc §8.1, §15).
type Config struct {
	// SessionTTL is passed straight through to internal/mcp.NewSessionStore.
	SessionTTL time.Duration
}

// Handler is the Gin handler for design doc §8's
// POST /api/projects/{project_id}/mcp Streamable HTTP endpoint. It runs on
// the Member project router and handles protocol and sessions only.
type Handler struct {
	deps     Deps
	sessions *piperMCP.SessionStore
}

// NewHandler constructs a Handler.
func NewHandler(deps Deps, cfg Config) *Handler {
	return &Handler{
		deps:     deps,
		sessions: piperMCP.NewSessionStore(cfg.SessionTTL),
	}
}

// RegisterRoutes mounts the MCP endpoint on rg — a project-scoped router
// group that already carries :project_id and at least viewer role (see
// internal/notebook/execution.Handler.RegisterRoutes's doc comment for the
// sibling convention this mirrors; member_project.go registers this on
// every execution plane).
//
// Streamable HTTP (2025-06-18 and 2025-11-25): POST carries JSON-RPC; the
// server offers no standalone SSE stream, so GET answers 405 with
// Allow: POST; DELETE ends the caller's own session (204), and any other
// session id answers 404.
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/mcp", h.serveMCP)
	rg.GET("/mcp", func(c *gin.Context) {
		c.Header("Allow", http.MethodPost)
		httpx.Error(c, http.StatusMethodNotAllowed, "this MCP server offers no SSE stream; send requests with POST")
	})
	rg.DELETE("/mcp", h.deleteSession)
}

// session returns the caller's session named by the request's
// Mcp-Session-Id: it must exist, be unexpired, and be bound to this
// project and this caller's identity. A session id minted for another
// identity is not usable by a different authenticated caller, even one
// with access to the same project (a leaked id, or two users behind one
// proxy).
func (h *Handler) session(c *gin.Context, projectID string) (*piperMCP.Session, bool) {
	sess, ok := h.sessions.Get(c.GetHeader(piperMCP.SessionIDHeader))
	if !ok || sess.ProjectID != projectID || sess.IdentityID != identityIDFrom(c) {
		return nil, false
	}
	return sess, true
}

// deleteSession ends the caller's session: 204, 404 for a missing, expired
// or foreign session id, or 400 for another protocol version.
func (h *Handler) deleteSession(c *gin.Context) {
	pctx, _ := project.FromContext(c.Request.Context())
	sess, ok := h.session(c, pctx.ID)
	if !ok {
		httpx.Error(c, http.StatusNotFound, "unknown or expired MCP session")
		return
	}
	if !requireSessionVersion(c, sess) {
		return
	}
	h.sessions.Delete(sess.ID)
	c.Status(http.StatusNoContent)
}

func actorFrom(c *gin.Context, clientID string) execution.Actor {
	pctx, _ := project.FromContext(c.Request.Context())
	actor := execution.Actor{Role: pctx.Role, ClientID: clientID, ID: identityIDFrom(c)}
	return actor
}

// identityIDFrom returns the current request's resolved identity id, or ""
// when unauthenticated/trusted-mode has no identity — matching how
// actorFrom already treated a missing identity before this was split out.
func identityIDFrom(c *gin.Context) string {
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		return identity.ID
	}
	return ""
}

// serveMCP implements the Streamable HTTP POST endpoint: one JSON-RPC
// message per request, session issuance/validation, then dispatch. The
// Origin/Host (DNS-rebinding) check is made by the Home at its edge, against
// the request the client sent, before the request is relayed here
// (docs/design/control-execution-split.md §7).
func (h *Handler) serveMCP(c *gin.Context) {
	// The viewer floor is the route's, enforced where the request enters
	// (TestProjectRoutesEnforceDeclaredRole); tools that run code check
	// member themselves.
	pctx, _ := project.FromContext(c.Request.Context())

	body, ok := httpx.ReadBody(c)
	if !ok {
		return
	}
	req, invalid := piperMCP.ParseMessage(body)
	if invalid != nil {
		c.JSON(http.StatusOK, invalid)
		return
	}
	if req.Method == "initialize" {
		h.initialize(c, pctx.ID, req)
		return
	}

	sessionID := c.GetHeader(piperMCP.SessionIDHeader)
	if sessionID == "" {
		httpx.Error(c, http.StatusBadRequest, "missing "+piperMCP.SessionIDHeader+" header")
		return
	}
	sess, ok := h.session(c, pctx.ID)
	if !ok {
		// An invalid or expired session never falls back to a
		// sessionless call: 404 tells the client to re-initialize.
		httpx.Error(c, http.StatusNotFound, "unknown or expired MCP session")
		return
	}
	if !requireSessionVersion(c, sess) {
		return
	}
	h.sessions.Touch(sessionID)
	respond(c, h.handle(c, pctx.ID, sess.ClientID, req))
}

// initialize answers an initialize request. Only one that succeeded opens a
// session, bound to the MCP client id (clientInfo.name, design doc §8.1) and
// the negotiated protocol version; one answered with a JSON-RPC error leaves
// nothing behind.
func (h *Handler) initialize(c *gin.Context, projectID string, req piperMCP.Request) {
	// Params that do not decode are the server's to refuse.
	var params piperMCP.InitializeParams
	_ = json.Unmarshal(req.Params, &params)
	clientID := strings.TrimSpace(params.ClientInfo.Name)
	if clientID == "" {
		clientID = "mcp-unknown-client"
	}
	resp := h.handle(c, projectID, clientID, req)
	if resp != nil && resp.Error == nil {
		var result piperMCP.InitializeResult
		err := json.Unmarshal(resp.Result, &result)
		if err != nil {
			httpx.InternalError(c, err, "failed to create MCP session")
			return
		}
		sess, err := h.sessions.Create(identityIDFrom(c), projectID, clientID, result.ProtocolVersion)
		if err != nil {
			httpx.InternalError(c, err, "failed to create MCP session")
			return
		}
		c.Header(piperMCP.SessionIDHeader, sess.ID)
	}
	respond(c, resp)
}

// handle dispatches one message as the caller, through clientID.
func (h *Handler) handle(c *gin.Context, projectID, clientID string, req piperMCP.Request) *piperMCP.Response {
	ctx := withRequestScope(c.Request.Context(), actorFrom(c, clientID), projectID)
	server := h.buildServer(projectID)
	if h.deps.Tools != nil {
		for name, tool := range h.deps.Tools(c.Request, clientID) {
			server.Tools[name] = audited(name, tool)
		}
	}
	return server.Handle(ctx, req)
}

// respond writes resp, or 202 Accepted with no body for a notification.
func respond(c *gin.Context, resp *piperMCP.Response) {
	if resp == nil {
		c.Status(http.StatusAccepted)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// requireSessionVersion checks that the request names the protocol version
// its session negotiated, and answers 400 when it does not.
func requireSessionVersion(c *gin.Context, sess *piperMCP.Session) bool {
	got := c.GetHeader(piperMCP.ProtocolVersionHeader)
	if got == sess.ProtocolVersion {
		return true
	}
	httpx.Error(c, http.StatusBadRequest, fmt.Sprintf("%s must be %q, the version this session negotiated, got %q", piperMCP.ProtocolVersionHeader, sess.ProtocolVersion, got))
	return false
}

func (h *Handler) buildServer(projectID string) *piperMCP.Server {
	d := toolDeps{Notebooks: h.deps.Notebooks, Executions: h.deps.Executions, Start: h.deps.Start}
	return &piperMCP.Server{
		Info:              piperMCP.ServerInfo{Name: ServerName, Version: ServerVersion},
		Instructions:      "This server is the Piper project " + projectID + ".\n" + instructions,
		Tools:             d.tools(),
		ResourceTemplates: resourceTemplates(),
		ReadResource:      d.readResource,
	}
}

// projectIDFrom/actorFromCtx are small accessors tools.go/resources.go use
// instead of importing gin — keeps those two files transport-agnostic, only
// this file and context.go know about *gin.Context / requestScope's plumbing.
func projectIDFrom(ctx context.Context) string         { return requestScopeFrom(ctx).ProjectID }
func actorFromCtx(ctx context.Context) execution.Actor { return requestScopeFrom(ctx).Actor }
