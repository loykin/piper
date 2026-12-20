package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
		c.JSON(http.StatusMethodNotAllowed, gin.H{"error": "this MCP server offers no SSE stream; send requests with POST"})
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

// deleteSession ends the caller's session: 204, or 404 for a missing,
// expired or foreign session id.
func (h *Handler) deleteSession(c *gin.Context) {
	pctx, _ := project.FromContext(c.Request.Context())
	sess, ok := h.session(c, pctx.ID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown or expired MCP session"})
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

// peekedInitialize is a tolerant, partial decode of a single JSON-RPC
// request object used only to answer two questions before the real
// internal/mcp.Server dispatch runs: is this the "initialize" call (which gets
// the MCP-Protocol-Version-header exemption and mints a new session), and
// if so, what MCP client id should the new session bind to (design doc
// §8.1: session bound to "MCP client ID (the clientInfo of the initialize request)").
type peekedInitialize struct {
	Method string `json:"method"`
	Params struct {
		ClientInfo struct {
			Name string `json:"name"`
		} `json:"clientInfo"`
	} `json:"params"`
}

// peekInitialize reports whether body is a single (non-batch) JSON-RPC
// request and, if so, decodes it loosely. A batch request (starts with
// '[') is never treated as an initialize call — real MCP clients always
// send "initialize" alone, and design doc §8.1's session bootstrap only
// needs to special-case that one well-known shape.
func peekInitialize(body []byte) (peekedInitialize, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return peekedInitialize{}, false
	}
	var p peekedInitialize
	if err := json.Unmarshal(trimmed, &p); err != nil {
		return peekedInitialize{}, false
	}
	return p, true
}

// serveMCP implements the Streamable HTTP POST endpoint:
// MCP-Protocol-Version negotiation, session issuance/validation, then
// JSON-RPC dispatch. The Origin/Host (DNS-rebinding) check is made by the
// Home at its edge, against the request the client sent, before the
// request is relayed here (docs/design/control-execution-split.md §7).
func (h *Handler) serveMCP(c *gin.Context) {
	// The viewer floor is the route's, enforced where the request enters
	// (TestProjectRoutesEnforceDeclaredRole); tools that run code check
	// member themselves.
	pctx, _ := project.FromContext(c.Request.Context())

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "read request body failed"})
		return
	}

	peeked, isSingle := peekInitialize(body)
	isInitialize := isSingle && peeked.Method == "initialize"

	if err := piperMCP.ValidateProtocolVersionHeader(c.GetHeader(piperMCP.ProtocolVersionHeader), isInitialize); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var clientID string
	if isInitialize {
		clientID = strings.TrimSpace(peeked.Params.ClientInfo.Name)
		if clientID == "" {
			clientID = "mcp-unknown-client"
		}
	} else {
		sessionID := c.GetHeader(piperMCP.SessionIDHeader)
		if sessionID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing " + piperMCP.SessionIDHeader + " header"})
			return
		}
		sess, ok := h.session(c, pctx.ID)
		if !ok {
			// An invalid or expired session never falls back to a
			// sessionless call: 404 tells the client to re-initialize.
			c.JSON(http.StatusNotFound, gin.H{"error": "unknown or expired MCP session"})
			return
		}
		h.sessions.Touch(sessionID)
		clientID = sess.ClientID
	}

	actor := actorFrom(c, clientID)
	ctx := withRequestScope(c.Request.Context(), actor, pctx.ID)

	server := h.buildServer(pctx.ID)
	out, hasResponse := server.HandleMessage(ctx, body)

	// Only an initialize that succeeded opens a session; one answered with
	// a JSON-RPC error leaves nothing behind.
	if isInitialize && hasResponse && initializeSucceeded(out) {
		sess, err := h.sessions.Create(actor.ID, pctx.ID, clientID)
		if err != nil {
			httpx.InternalError(c, err, "failed to create MCP session")
			return
		}
		c.Header(piperMCP.SessionIDHeader, sess.ID)
	}

	if !hasResponse {
		// Pure notification (or all-notification batch): design doc /
		// Streamable HTTP spec both call for 202 Accepted with no body.
		c.Status(http.StatusAccepted)
		return
	}
	c.Data(http.StatusOK, "application/json", out)
}

// initializeSucceeded reports whether out, the response to a single
// initialize request, carries a result rather than an error.
func initializeSucceeded(out []byte) bool {
	var resp piperMCP.Response
	return json.Unmarshal(out, &resp) == nil && resp.Error == nil && len(resp.Result) > 0
}

func (h *Handler) buildServer(projectID string) *piperMCP.Server {
	d := toolDeps{Notebooks: h.deps.Notebooks, Executions: h.deps.Executions}
	return &piperMCP.Server{
		Info:              piperMCP.ServerInfo{Name: ServerName, Version: ServerVersion},
		Instructions:      "Piper-managed Jupyter notebooks for project " + projectID + ": read notebooks and files, run notebooks or cells on a running notebook server (subject to the project's execution policy, which may require admin approval), and follow or cancel those executions.",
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
