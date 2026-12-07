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
		return membertunnel.LocalConnection()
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
	// Member-scoped system routes: a Member's settings, storage settings
	// and system credentials, relayed with a system delegation
	// (docs/design/control-execution-split.md §7).
	userAPI.Any(memberSystemPrefix+"/*rest", p.requireSystemAdmin(), p.relaySystem(routing, owners, refFor))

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

	// Everything else under a project belongs to its owner.
	r.NoRoute(p.relayProject(owners, refFor))

	return r
}

// splitProjectPath splits a project-owned path, /api/projects/{p}/rest or
// /projects/{p}/rest, into the project id and rest. api reports the /api
// form. ok is false for any other path, and for the project resource itself
// (an empty rest), which is the Home's own.
func splitProjectPath(path string) (projectID, rest string, api, ok bool) {
	trimmed, api := strings.CutPrefix(path, "/api/projects/")
	if !api {
		var found bool
		if trimmed, found = strings.CutPrefix(path, "/projects/"); !found {
			return "", "", false, false
		}
	}
	projectID, rest, found := strings.Cut(trimmed, "/")
	if !found || projectID == "" || rest == "" {
		return "", "", false, false
	}
	return projectID, "/" + rest, api, true
}

// relayProject is the Home's NoRoute handler. For a project-owned path it
// authenticates the caller, resolves the project and the caller's role
// (project.Authorize, viewer floor; the owner's router enforces each
// route's own role), applies the MCP Origin/Host edge check, and relays the
// request to the owning Member over its transport's project HTTP stream,
// with a delegation signed for that call. Every project request takes this
// one path: bodies, Range requests, downloads and event streams pass
// through unbuffered. A mutation (any method but GET and HEAD) without an
// Idempotency-Key gets one, which the owner's router records
// (projectclient.RecordMutations). It is fail closed by construction: the
// Home mounts no Member handler, so a path the owner does not serve
// answers 404 there. Any other unmatched path answers gin's 404.
func (p *App) relayProject(owners func(memberID string) (membertunnel.Transport, error), refFor func(projectID, memberID string) project.ProjectRef) gin.HandlerFunc {
	authenticate := p.authenticateUser()
	// The MCP endpoint's DNS-rebinding defense is an edge check: it is made
	// here, against the Origin and Host the client actually sent, not on
	// the Member, which sees the relayed request.
	mcpEdge := piperMCP.OriginHostPolicy{AllowedOrigins: p.cfg.MCPAllowedOrigins, AllowedHosts: p.cfg.MCPAllowedHosts}
	return func(c *gin.Context) {
		projectID, rest, api, ok := splitProjectPath(c.Request.URL.Path)
		if !ok {
			c.Abort() // gin writes its default 404
			return
		}
		if authenticate(c); c.IsAborted() {
			return
		}
		if !project.Authorize(c, p.repos.Directory, p.cfg.Auth.Authorizer, projectID, security.ProjectRoleViewer) {
			return
		}
		c.Abort()
		if api && rest == "/mcp" {
			if err := mcpEdge.Validate(c.Request); err != nil {
				c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
				return
			}
		}
		projectContext, _ := project.FromContext(c.Request.Context())
		owner, err := owners(projectContext.OwnerMemberID)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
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
			c.JSON(status, gin.H{"error": err.Error()})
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
// behind requireSystemAdmin. Settings, storage settings and system
// credentials belong to each Member's execution plane; the Home has none of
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
			c.JSON(http.StatusNotFound, gin.H{"error": "member not found"})
			return
		}
		owner, err := owners(memberID)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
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
			c.JSON(status, gin.H{"error": err.Error()})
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
	members, err := p.repos.Federation.ListMembers(ctx, routing.HomeID, 0, 0)
	if err != nil {
		return false, err
	}
	for _, member := range members {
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

func (p *App) authenticateUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		authenticator := p.cfg.Auth.Authenticator
		if authenticator == nil {
			c.Next()
			return
		}
		identity, err := authenticator.Authenticate(c.Request.Context(), c.Request)
		if err != nil {
			security.RespondUnauthorized(c, err.Error())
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

// requireSystemAdmin returns a Gin middleware that allows only system admins.
// In trusted mode all requests pass through.
func (p *App) requireSystemAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		authorizer := p.cfg.Auth.Authorizer
		if authorizer == nil {
			c.Next()
			return
		}
		identity, _ := security.IdentityFromContext(c.Request.Context())
		if identity == nil {
			security.RespondUnauthorized(c, "")
			return
		}
		if err := authorizer.AuthorizeSystem(c.Request.Context(), identity); err != nil {
			security.RespondForbidden(c, "system admin required")
			return
		}
		c.Next()
	}
}
