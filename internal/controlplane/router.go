package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/loykin/piper/internal/federation"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/listing"
	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/ui"
)

// Serve runs the control listener (UI and /api) on addr (cfg.Addr when
// empty) until ctx ends, with routing as the way to each project's owner.
// The bundling root runs the execution plane's workload listener beside it
// when a Local Member exists.
func (a *App) Serve(ctx context.Context, addr string, extra http.Handler, routing Routing) error {
	handler := a.Handler(extra, routing)
	for i := len(a.cfg.Middleware) - 1; i >= 0; i-- {
		handler = a.cfg.Middleware[i](handler)
	}
	if addr == "" {
		addr = a.cfg.Addr
	}
	if addr == "" {
		addr = DefaultHTTPAddr
	}
	return httpx.ListenAndServe(ctx, "control", addr, a.cfg.TLS, handler)
}

// Routing is how the Home reaches each project's owner.
type Routing struct {
	// HomeID enables the federation directory routes and is the Home id
	// delegations are bound to ("" → project.LocalHomeID, no federation
	// routes).
	HomeID string
	// Local is the in-process transport to the Local Member, built for
	// HomeID; nil means this Home has no Local Member (control-plane-only
	// Home, docs/design/control-execution-split.md §4).
	Local membertunnel.Transport
	// LocalRuntime is the Local Member's runtime.type.
	LocalRuntime string
	// Remote is the Home's remote Members: each connected one's transport
	// and each one's connection state (the tunnel server); nil when the
	// Home has none.
	Remote membertunnel.Remotes
	// Owner validates the owner chosen at project create. Nil means the
	// Local Member: an empty owner_member_id or member-local resolves to it,
	// and without a Local Member an empty owner_member_id answers 400.
	Owner project.OwnerResolver
}

// connection is memberID's connection state: the Local Member is connected
// whenever this Home runs one; a remote Member's state is the tunnel
// server's, and without one every remote Member is never_connected.
func (r Routing) connection(memberID string) membertunnel.Connection {
	if memberID == project.LocalMemberID && r.Local != nil {
		return membertunnel.LocalConnection(r.LocalRuntime)
	}
	if memberID != project.LocalMemberID && r.Remote != nil {
		return r.Remote.Connection(memberID)
	}
	return membertunnel.Connection{State: membertunnel.ConnectionNeverConnected}
}

// errNoLocalMember answers a project create without an owner on a Home that
// has no Local Member.
var errNoLocalMember = errors.New("owner_member_id is required: this Home has no Local Member")

// DefaultOwner is the owner resolver of a Home whose only possible owners
// are its Local Member (hasLocal) and the configured remote Members
// (remote): an empty owner_member_id is member-local when the Home has a
// Local Member and an error otherwise.
func DefaultOwner(hasLocal bool, remote map[string]bool) project.OwnerResolver {
	return func(_, requested string) (string, error) {
		switch {
		case requested == "" && hasLocal, requested == project.LocalMemberID && hasLocal:
			return project.LocalMemberID, nil
		case requested == "":
			return "", errNoLocalMember
		case remote[requested]:
			return requested, nil
		default:
			return "", fmt.Errorf("unknown Owner Member %q", requested)
		}
	}
}

// Handler builds the control plane's router. It registers only
// control-plane routes (auth, users, the project directory and members,
// federation and the relay to each Member's system routes, UI). Every other
// /api/projects/{p}/… and /projects/{p}/… path is the owner's: the NoRoute
// handler relays it to the owning Member through the Member boundary
// (relayProject), the in-process transport for the Local Member and the
// tunnel for a remote one (docs/design/control-execution-split.md §1). No
// execution-plane handler is mounted here.
func (p *App) Handler(extra http.Handler, routing Routing) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	// An unmatched path (empty FullPath) is relayed to the owner, whose
	// router applies each route's own limit; the Home applies only the blob
	// ceiling to it. Every other unmatched path answers 404 unread.
	r.Use(httpx.LimitRequestBody(httpx.MaxRequestBodyBytes, func(fullPath string) bool { return fullPath == "" }))
	r.Use(httpx.PrometheusMetrics())

	// Caller-provided routes run before Piper routes. Authentication is applied
	// only to user-facing groups below; workload routes use a separate credential.
	r.Use(func(c *gin.Context) {
		if extra != nil {
			rw := &responseRecorder{ResponseWriter: c.Writer}
			extra.ServeHTTP(rw, c.Request)
			if rw.written {
				c.Abort()
				return
			}
		}
		c.Next()
	})

	homeID := refHomeID(routing.HomeID)
	owners := func(memberID string) (membertunnel.Transport, error) {
		if memberID == project.LocalMemberID && routing.Local != nil {
			return routing.Local, nil
		}
		if memberID != project.LocalMemberID && routing.Remote != nil {
			if remote, ok := routing.Remote.Client(memberID); ok {
				return remote, nil
			}
		}
		return nil, fmt.Errorf("%w: member %q", memberclient.ErrMemberUnavailable, memberID)
	}
	owner := routing.Owner
	if owner == nil {
		owner = DefaultOwner(routing.Local != nil, nil)
	}
	member := &memberclient.RoutingClient{Resolve: func(ref project.ProjectRef) (memberclient.Client, error) {
		owner, err := owners(ref.MemberID)
		if err != nil {
			return nil, err
		}
		return owner, nil
	}}
	refFor := func(projectID, memberID string) project.ProjectRef {
		return project.ProjectRef{HomeID: homeID, MemberID: memberID, ProjectID: projectID}
	}

	userAPI := r.Group("/api", p.authenticateUser())
	p.registerAuthRoutes(r, userAPI, routing.HomeID != "")

	// Project management — logged-in users can list; create/delete is system-admin.
	var projectCreator project.Creator
	if routing.HomeID != "" {
		projectCreator = func(ctx context.Context, value *project.Project, actorID string) error {
			return p.federation.CreateProject(ctx, routing.HomeID, value, actorID)
		}
	}
	projectHandler := project.NewHandlerWithDirectory(p.repos.Directory, p.cfg.Auth.Authorizer, owner, projectCreator)
	projectHandler.WithBeforeCreate(func(ctx context.Context, value *project.Project) error {
		// The owner creates its own projects row before the directory entry
		// is written (memberclient.Client.CreateProject). An unreachable
		// owner fails the call, so the create answers 503 and nothing is
		// written on the Home.
		return member.CreateProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, refFor(value.ID, value.OwnerMemberID))
	})
	projectHandler.WithBeforeDelete(func(ctx context.Context, value *project.Project) error {
		// The owner deletes everything it owns, including its own projects
		// row (memberclient.Client.DeleteProject); the handler then deletes
		// the Home's directory entry, a row of another table in another
		// database. An unreachable Member fails the call, so the delete
		// aborts with 503.
		return member.DeleteProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, refFor(value.ID, value.OwnerMemberID))
	})
	projectHandler.RegisterRoutes(userAPI)
	if routing.HomeID != "" {
		federation.NewHandler(p.repos.Federation, routing.HomeID, p.cfg.Auth.Authorizer, routing.connection).RegisterRoutes(userAPI.Group("/system"))
	}
	p.registerSettings(userAPI)
	// Member-scoped system routes: a Member's settings and system
	// credentials, relayed with a system delegation
	// (docs/design/control-execution-split.md §7).
	userAPI.Any(memberSystemPrefix+"/*rest", security.RequireSystemAdmin(p.cfg.Auth.Authorizer), p.relaySystem(routing, owners, refFor))

	// The control listener serves no workload route: /store lives only on
	// the workload listener (WorkloadHandler), so the address a workload is
	// given carries no /api. Its /metrics is the process registry only.
	httpx.RegisterHealth(r)
	r.GET("/metrics", httpx.MetricsAuth(p.cfg.MetricsToken), gin.WrapH(promhttp.Handler()))

	// JupyterLab requests /custom/custom.css as an absolute path (no base_url prefix).
	// The file is empty by convention — it is a user customization hook.
	r.GET("/custom/*path", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/css; charset=utf-8", nil)
	})

	// SPA — served under /ui/; root redirects for convenience
	r.GET("/", func(c *gin.Context) { c.Redirect(http.StatusFound, "/ui/") })
	r.GET("/ui", func(c *gin.Context) { c.Redirect(http.StatusMovedPermanently, "/ui/") })
	r.GET("/ui/*filepath", gin.WrapH(http.StripPrefix("/ui", ui.Handler())))

	// The MCP endpoint is the one project route an agent token opens
	// (docs/decisions/0011-agent-tokens-authenticate-only-mcp.md): its edge
	// check (Origin/Host, CORS) runs first, then its own authentication,
	// then the same relay. It is the endpoint's only public path; the
	// Member serves no /projects/{p}/mcp.
	relay := p.relayToOwner(owners, refFor)
	r.Any("/api/projects/:project_id/mcp", p.checkMCPEdge(), p.authenticateMCP(), p.authorizeProject(), relay)

	// Everything else under a project belongs to its owner.
	r.NoRoute(p.relayProject(relay))

	return r
}

// projectOfPath is the project id of a project-owned path,
// /api/projects/{p}/rest or /projects/{p}/rest. ok is false for any other
// path, and for the project resource itself (an empty rest), which is the
// Home's own.
func projectOfPath(path string) (projectID string, ok bool) {
	trimmed, found := strings.CutPrefix(path, "/api/projects/")
	if !found {
		if trimmed, found = strings.CutPrefix(path, "/projects/"); !found {
			return "", false
		}
	}
	projectID, rest, found := strings.Cut(trimmed, "/")
	if !found || projectID == "" || rest == "" {
		return "", false
	}
	return projectID, true
}

// relayProject is the Home's NoRoute handler. For a project-owned path it
// authenticates the caller with the session credential, resolves the
// project and the caller's role (authorizeProject), and relays the request
// to the owning Member (relay). Any other unmatched path answers gin's 404.
// It is fail closed by construction: the Home mounts no Member handler, so
// a path the owner does not serve answers 404 there.
func (p *App) relayProject(relay gin.HandlerFunc) gin.HandlerFunc {
	authenticate := p.authenticateUser()
	authorize := p.authorizeProject()
	return func(c *gin.Context) {
		if _, ok := projectOfPath(c.Request.URL.Path); !ok {
			c.Abort() // gin writes its default 404
			return
		}
		for _, step := range []gin.HandlerFunc{authenticate, authorize, relay} {
			if step(c); c.IsAborted() {
				return
			}
		}
	}
}

// authorizeProject resolves the request path's project and the caller's
// role in it (project.Authorize, viewer floor; the owner's router enforces
// each route's own role). It runs after an authenticate step.
func (p *App) authorizeProject() gin.HandlerFunc {
	return func(c *gin.Context) {
		projectID, _ := projectOfPath(c.Request.URL.Path)
		if !project.Authorize(c, p.repos.Directory, p.cfg.Auth.Authorizer, projectID, security.ProjectRoleViewer) {
			return
		}
		c.Next()
	}
}

// checkMCPEdge is the MCP endpoint's DNS-rebinding defense and its CORS.
// It is made on the Home, against the Origin and Host the client actually
// sent, not on the Member, which sees the relayed request. It runs before
// authentication, so a browser's preflight (which carries no credential)
// from an allowed origin is answered here, and a disallowed Origin or Host
// is refused before any credential is read. A request from an allowed
// origin gets Access-Control-Allow-Origin and can read Mcp-Session-Id. No
// Access-Control-Allow-Credentials is sent: a browser client authenticates
// with an agent token in Authorization, never with the user's cookies.
func (p *App) checkMCPEdge() gin.HandlerFunc {
	policy := piperMCP.OriginHostPolicy{AllowedOrigins: p.cfg.MCPAllowedOrigins, AllowedHosts: p.cfg.MCPAllowedHosts}
	return func(c *gin.Context) {
		header := c.Writer.Header()
		header.Add("Vary", "Origin")
		if err := policy.Validate(c.Request); err != nil {
			security.RespondForbidden(c, err.Error())
			return
		}
		origin := c.GetHeader("Origin")
		if origin == "" {
			c.Next()
			return
		}
		header.Set("Access-Control-Allow-Origin", origin)
		header.Set("Access-Control-Expose-Headers", piperMCP.SessionIDHeader)
		if c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != "" {
			header.Set("Access-Control-Allow-Methods", "POST, DELETE")
			header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, "+piperMCP.SessionIDHeader+", "+piperMCP.ProtocolVersionHeader)
			header.Set("Access-Control-Max-Age", "600")
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// relayToOwner relays an authorized project request to the owning Member
// over its transport's project HTTP stream, with a delegation signed for
// that call: the caller's id and resolved role. Bodies, Range requests,
// downloads and event streams pass through unbuffered. A mutation (any
// method but GET and HEAD) without an Idempotency-Key gets one, which the
// owner's router records on its JSON API routes
// (projectclient.RecordMutations). It is the last
// step of every project request the Home does not serve itself.
func (p *App) relayToOwner(owners func(memberID string) (membertunnel.Transport, error), refFor func(projectID, memberID string) project.ProjectRef) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Abort()
		projectContext, _ := project.FromContext(c.Request.Context())
		owner, err := owners(projectContext.OwnerMemberID)
		if err != nil {
			httpx.Error(c, http.StatusServiceUnavailable, err.Error())
			return
		}
		auth := memberclient.AuthContext{Role: projectContext.Role}
		if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
			auth.ActorID = identity.ID
		}
		ref := refFor(projectContext.ID, projectContext.OwnerMemberID)
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.GetHeader(projectclient.IdempotencyKeyHeader) == "" {
			c.Request.Header.Set(projectclient.IdempotencyKeyHeader, uuid.NewString())
		}
		if err := owner.ServeProjectHTTP(c.Request.Context(), auth, ref, c.Writer, c.Request); err != nil && !c.Writer.Written() {
			status := http.StatusBadGateway
			if errors.Is(err, memberclient.ErrMemberUnavailable) {
				status = http.StatusServiceUnavailable
			}
			httpx.Error(c, status, err.Error())
		}
	}
}

// memberSystemPrefix is the Home's path for one Member's system routes;
// the rest of the path is that Member's /system/… route.
const memberSystemPrefix = "/system/federation/members/:member_id"

// relaySystem relays a Member-scoped system request,
// /api/system/federation/members/{m}/{rest}, to Member m's system router as
// /system/{rest}, with a system delegation: an empty project id and the
// admin role (docs/design/control-execution-split.md §5, §7). It runs only
// behind security.RequireSystemAdmin. Settings and system credentials
// belong to each Member's execution plane; the Home has none of
// its own. A Member the Home does not know (neither its Local Member nor in
// its federation directory) answers 404; a known Member the Home cannot
// reach answers 503; a path the Member does not serve answers 404 there.
func (p *App) relaySystem(routing Routing, owners func(memberID string) (membertunnel.Transport, error), refFor func(projectID, memberID string) project.ProjectRef) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID := c.Param("member_id")
		known, err := p.knownMember(c.Request.Context(), routing, memberID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		if !known {
			httpx.Error(c, http.StatusNotFound, "member not found")
			return
		}
		owner, err := owners(memberID)
		if err != nil {
			httpx.Error(c, http.StatusServiceUnavailable, err.Error())
			return
		}
		auth := memberclient.AuthContext{Role: security.ProjectRoleAdmin}
		if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
			auth.ActorID = identity.ID
		}
		req := c.Request.Clone(c.Request.Context())
		u := *req.URL
		u.Path = "/system" + c.Param("rest")
		u.RawPath = ""
		req.URL = &u
		if err := owner.ServeProjectHTTP(c.Request.Context(), auth, refFor("", memberID), c.Writer, req); err != nil && !c.Writer.Written() {
			status := http.StatusBadGateway
			if errors.Is(err, memberclient.ErrMemberUnavailable) {
				status = http.StatusServiceUnavailable
			}
			httpx.Error(c, status, err.Error())
		}
	}
}

// knownMember reports whether memberID is a Member of this Home: its Local
// Member, or an enabled Member of its federation directory.
func (p *App) knownMember(ctx context.Context, routing Routing, memberID string) (bool, error) {
	if memberID == project.LocalMemberID {
		return routing.Local != nil, nil
	}
	if routing.HomeID == "" {
		return false, nil
	}
	members, err := p.repos.Federation.ListMembers(ctx, routing.HomeID, listing.Query{})
	if err != nil {
		return false, err
	}
	for _, member := range members.Items {
		if member.ID == memberID && member.Enabled {
			return true, nil
		}
	}
	return false, nil
}

// ── responseRecorder ────────────────────────────────────────────────────────

type responseRecorder struct {
	gin.ResponseWriter
	written bool
}

func (rw *responseRecorder) WriteHeader(code int) {
	rw.written = true
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseRecorder) Write(b []byte) (int, error) {
	rw.written = true
	return rw.ResponseWriter.Write(b)
}

// ── helpers ──────────────────────────────────────────────────────────────────

// authenticateMCP authenticates the MCP route: an agent token when the
// bearer credential carries the agent prefix and the auth composition
// authenticates agent tokens, else the session credential
// (authenticateUser). No other route reads an agent token.
func (p *App) authenticateMCP() gin.HandlerFunc {
	user := p.authenticateUser()
	agents := p.cfg.Auth.AgentAuthenticator
	return func(c *gin.Context) {
		if agents == nil || !security.IsAgentToken(c.Request) {
			user(c)
			return
		}
		identity, err := agents.AuthenticateAgent(c.Request.Context(), c.Request)
		if err != nil {
			security.RespondAuthenticationError(c, err)
			return
		}
		c.Request = c.Request.WithContext(security.WithIdentity(c.Request.Context(), identity))
		c.Next()
	}
}

func (p *App) authenticateUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		authenticator := p.cfg.Auth.Authenticator
		if authenticator == nil {
			c.Next()
			return
		}
		identity, err := authenticator.Authenticate(c.Request.Context(), c.Request)
		if err != nil {
			security.RespondAuthenticationError(c, err)
			return
		}
		// Somebody else knows this password: nothing works until it is
		// changed, except changing it and signing out.
		if identity != nil && identity.MustChangePassword && !strings.HasPrefix(c.FullPath(), "/api/auth/") {
			c.AbortWithStatusJSON(http.StatusForbidden, httpx.ErrorResponse{
				Error: "choose a new password first", Code: "password_change_required",
			})
			return
		}
		if identity != nil {
			c.Request = c.Request.WithContext(
				security.WithIdentity(c.Request.Context(), identity),
			)
		}
		c.Next()
	}
}
