package app

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/internal/ui"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/federation"
	piperMCP "github.com/loykin/piper/pkg/mcp"
	"github.com/loykin/piper/pkg/pipeline/run"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
)

const maxRequestBodyBytes int64 = 1 << 20

// maxBlobRequestBodyBytes bounds the built-in file store's PUT and the
// project upload create — both carry real artifacts (model
// checkpoints, log bundles) that routinely exceed maxRequestBodyBytes, which
// exists to bound JSON API payload abuse, not blob transfer.
const maxBlobRequestBodyBytes int64 = 4 << 30 // 4 GiB

// isBlobRoute reports whether fullPath is one of the artifact-transfer routes
// that must use maxBlobRequestBodyBytes instead of the JSON-API default.
// Matched by suffix: the store route lives on the workload router and
// ".../uploads" (create) on the Member project router (behind
// /projects/:project_id, no /api prefix).
func isBlobRoute(fullPath string) bool {
	return access.IsStoreRoute(fullPath) ||
		strings.HasSuffix(fullPath, "/projects/:project_id/uploads")
}

var (
	httpRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "piper_http_requests_total", Help: "HTTP requests handled by Piper."},
		[]string{"method", "route", "status"},
	)
	httpDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{Name: "piper_http_request_duration_seconds", Help: "HTTP request latency by route."},
		[]string{"method", "route"},
	)
)

func init() {
	prometheus.MustRegister(httpRequests, httpDuration)
}

// ServeOption customizes the behavior of Serve
type ServeOption struct {
	// Extra is an additional http.Handler injected by the caller.
	// It is invoked before the piper API (auth, custom routes, etc.).
	//
	//   p.Serve(ctx, piper.ServeOption{
	//       Extra: myRouter,  // chi, gin, echo, etc.
	//   })
	Extra http.Handler

	// Addr overrides Config.Server.Addr when non-empty.
	Addr string

	// RemoteMember returns the transport of a connected remote Member (the
	// Home's tunnel server, membertunnel.Server.Client). Nil means the Home
	// has no remote Members. The Local Member is always reached through the
	// in-process transport; this only adds the remote ones.
	RemoteMember func(memberID string) (membertunnel.Transport, bool)

	// ProjectOwner validates the Owner Member selected when creating a Home
	// project. Nil keeps standalone behavior (Local Member ownership).
	ProjectOwner project.OwnerResolver

	// HomeID enables Home-owned federation directory endpoints and is the
	// Home id every delegation is bound to. Empty keeps embedded/standalone
	// servers free of federation control-plane routes and binds delegations
	// to project.LocalHomeID.
	HomeID string
}

// DefaultHTTPAddr is the control listener's bind address (server.http_addr)
// when none is configured.
const DefaultHTTPAddr = ":8080"

// DefaultWorkloadAddr is the workload listener's bind address
// (runtime.workload_addr) when none is configured.
const DefaultWorkloadAddr = ":8081"

// Serve runs both listeners until ctx ends or one of them fails: the control
// listener (UI and /api, server.http_addr or opt.Addr) and the execution
// plane's workload listener (/store, /metrics, /health at
// runtime.workload_addr; see ServeWorkload). Both use server.tls. Library
// users can call this directly or mount Handler and WorkloadHandler on their
// own servers.
func (p *App) Serve(ctx context.Context, opt ServeOption) error {
	if p.control == nil {
		return fmt.Errorf("serve: an execution-only App has no control plane; use ServeWorkload")
	}
	handler := p.newRouter(opt.Extra, homeRouting{homeID: opt.HomeID, remote: opt.RemoteMember, owner: opt.ProjectOwner})

	// Apply middleware chain (Config.Hooks.Middleware)
	for i := len(p.cfg.Hooks.Middleware) - 1; i >= 0; i-- {
		handler = p.cfg.Hooks.Middleware[i](handler)
	}

	addr := p.cfg.Server.Addr
	if opt.Addr != "" {
		addr = opt.Addr
	}
	if addr == "" {
		addr = DefaultHTTPAddr
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 2)
	go func() { errCh <- p.listenAndServe(ctx, "control", addr, handler) }()
	go func() { errCh <- p.ServeWorkload(ctx) }()
	err := <-errCh
	cancel()
	if second := <-errCh; err == nil {
		err = second
	}
	return err
}

// ServeWorkload serves only the execution plane's workload listener
// (WorkloadHandler: /store for docker and k8s, /metrics, /health) on
// runtime.workload_addr, with server.tls. Serve runs it beside the control
// listener; a Member runs it alone. Its own docker containers and k8s pods
// reach its own store through runtime.workload_url, which points here, with
// tokens from its own workload_key (docs/design/control-execution-split.md
// §3). It exposes no user API or UI.
func (p *App) ServeWorkload(ctx context.Context) error {
	addr := p.cfg.Runtime.WorkloadAddr
	if addr == "" {
		addr = DefaultWorkloadAddr
	}
	return p.listenAndServe(ctx, "workload", addr, p.WorkloadHandler())
}

// WorkloadHandler returns the workload router (/store for docker and k8s,
// /metrics, /health) for embedders that run their own http.Server. Nothing
// else is mounted on it: no /api, no UI, no project proxy.
func (p *App) WorkloadHandler() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(limitRequestBody(maxRequestBodyBytes))
	r.Use(prometheusHTTPMetrics())
	// Baremetal steps use the store directly, so it has no /store.
	if p.cfg.Runtime.Type == RuntimeDocker || p.cfg.Runtime.Type == RuntimeK8s {
		p.access.RegisterStore(r)
	}
	registerHealth(r)
	r.GET("/metrics", p.metricsAuth(), p.newMetricsHandler())
	return r
}

// listenAndServe serves handler on addr until ctx ends, over TLS when
// server.tls is enabled. name labels the listener in logs.
func (p *App) listenAndServe(ctx context.Context, name, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally unset: SSE streaming endpoints require
		// an unbounded write deadline.
	}
	srv.Protocols = new(http.Protocols)
	srv.Protocols.SetHTTP1(true)
	srv.Protocols.SetUnencryptedHTTP2(true)

	// Graceful shutdown
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	tlsCfg := p.cfg.Server.TLS
	if tlsCfg.Enabled {
		if tlsCfg.CertFile == "" || tlsCfg.KeyFile == "" {
			return fmt.Errorf("TLS enabled but cert_file or key_file not set")
		}
		cert, err := tls.LoadX509KeyPair(tlsCfg.CertFile, tlsCfg.KeyFile)
		if err != nil {
			return fmt.Errorf("failed to load TLS cert: %w", err)
		}
		srv.TLSConfig = &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}
		slog.Info("piper listener starting (HTTPS)", "listener", name, "addr", srv.Addr)
		if err := srv.ListenAndServeTLS("", ""); err != http.ErrServerClosed {
			return err
		}
		return nil
	}

	slog.Info("piper listener starting (HTTP)", "listener", name, "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}

// homeRouting is how the Home reaches each project's owner.
type homeRouting struct {
	// homeID enables the federation directory routes and is the Home id
	// delegations are bound to ("" → project.LocalHomeID, no federation
	// routes).
	homeID string
	// local is the transport to the Local Member; nil means this process's
	// own execution plane over the in-process transport (localTransport).
	local membertunnel.Transport
	// remote returns a connected remote Member's transport; nil when the
	// Home has none.
	remote func(memberID string) (membertunnel.Transport, bool)
	// owner validates the owner chosen at project create; nil means the
	// Local Member owns every project.
	owner project.OwnerResolver
}

// newRouter builds the control plane's router. It registers only
// control-plane routes (auth, users, the project directory and members,
// federation, system settings, UI) plus, until the run domain moves to the
// Member router (S6d), the run API over the typed Member RPC. Every other
// /api/projects/{p}/… and /projects/{p}/… path is the owner's: the NoRoute
// handler relays it to the owning Member through the Member boundary
// (relayProject), the in-process transport for the Local Member and the
// tunnel for a remote one (docs/design/control-execution-split.md §1). No
// execution-plane handler is mounted here.
func (p *App) newRouter(extra http.Handler, routing homeRouting) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(limitRequestBody(maxRequestBodyBytes))
	r.Use(prometheusHTTPMetrics())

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

	refHomeID := routing.homeID
	if refHomeID == "" {
		refHomeID = project.LocalHomeID
	}
	local := routing.local
	if local == nil {
		local = p.localTransport(refHomeID)
	}
	owners := func(memberID string) (membertunnel.Transport, error) {
		if memberID == "" || memberID == project.LocalMemberID {
			return local, nil
		}
		if routing.remote != nil {
			if remote, ok := routing.remote(memberID); ok {
				return remote, nil
			}
		}
		return nil, fmt.Errorf("%w: member %q", memberclient.ErrMemberUnavailable, memberID)
	}
	member := &memberclient.RoutingClient{Resolve: func(ref project.ProjectRef) (memberclient.Client, error) {
		owner, err := owners(ref.MemberID)
		if err != nil {
			return nil, err
		}
		return owner, nil
	}}
	refFor := func(projectID string) project.ProjectRef {
		return project.ProjectRef{HomeID: refHomeID, MemberID: project.LocalMemberID, ProjectID: projectID}
	}

	userAPI := r.Group("/api", p.authenticateUser())
	p.registerAuthRoutes(r, userAPI)
	p.registerAdminRoutes(userAPI)

	// Project management — logged-in users can list; create/delete is system-admin.
	var projectCreator project.Creator
	if routing.homeID != "" {
		projectCreator = func(ctx context.Context, value *project.Project, actorID string) error {
			return p.federationSvc.CreateProject(ctx, routing.homeID, value, actorID)
		}
	}
	projectHandler := project.NewHandlerWithDirectory(p.control.Directory, p.cfg.Auth.Authorizer, routing.owner, projectCreator)
	projectHandler.WithBeforeCreate(func(ctx context.Context, value *project.Project) error {
		// The owner creates its own projects row before the directory entry
		// is written (memberclient.Client.CreateProject). An unreachable
		// owner fails the call, so the create answers 503 and nothing is
		// written on the Home.
		ref := refFor(value.ID)
		ref.MemberID = value.OwnerMemberID
		return member.CreateProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, ref)
	})
	projectHandler.WithBeforeDelete(func(ctx context.Context, value *project.Project) error {
		// The owner deletes everything it owns, including its own projects
		// row (memberclient.Client.DeleteProject); the handler then deletes
		// the Home's directory entry, a row of another table in another
		// database. An unreachable Member fails the call, so the delete
		// aborts with 503.
		ref := refFor(value.ID)
		if value.OwnerMemberID != "" {
			ref.MemberID = value.OwnerMemberID
		}
		return member.DeleteProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, ref)
	})
	projectHandler.RegisterRoutes(userAPI)
	if routing.homeID != "" {
		federation.NewHandler(p.control.Federation, routing.homeID, p.cfg.Auth.Authorizer).RegisterRoutes(userAPI.Group("/system"))
	}
	// System-scoped credentials (e.g. the artifact-storage s3 credential).
	// They move behind the Member boundary in S6e.
	credential.NewHandler(p.credentials).RegisterRoutes(userAPI.Group("/system", p.requireSystemAdmin(), project.SystemContext()))

	// Run domain — the Home reaches the owner only through
	// memberclient.Client (the typed run RPC), over the same transports as
	// the relay. S6d moves it to the Member router.
	projectAPI := userAPI.Group("/projects/:project_id", project.Require(p.control.Directory, p.cfg.Auth.Authorizer, security.ProjectRoleViewer))
	run.NewHandler(run.HandlerDeps{
		Member:     member,
		ProjectRef: refFor,
		Hooks:      &piperRunHooks{p: p},
	}).RegisterRoutes(projectAPI)

	// The control listener serves no workload route: /store lives only on
	// the workload listener (WorkloadHandler), so the address a workload is
	// given carries no /api. Its /metrics is the process registry only.
	registerHealth(r)
	r.GET("/metrics", p.metricsAuth(), gin.WrapH(promhttp.Handler()))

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

func registerHealth(r gin.IRoutes) {
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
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

// streamedProjectAPI reports whether an /api/projects/{p}/rest path rides
// the project HTTP stream instead of the buffered relay: uploads (blobs of
// any size) and the project event stream (SSE). Browser proxies under
// /projects/{p}/ always stream. S6d puts every path on the stream.
func streamedProjectAPI(rest string) bool {
	return rest == "/uploads" || strings.HasPrefix(rest, "/uploads/") || rest == "/events"
}

// relayProject is the Home's NoRoute handler. For a project-owned path it
// authenticates the caller, resolves the project and the caller's role
// (project.Authorize, viewer floor; the owner's router enforces each
// route's own role), applies the MCP Origin/Host edge check, and relays the
// request to the owning Member through its transport with a delegation
// signed for that call. It is fail closed by construction: the Home mounts
// no Member handler, so a path the owner does not serve answers 404 there.
// Any other unmatched path answers gin's 404.
func (p *App) relayProject(owners func(memberID string) (membertunnel.Transport, error), refFor func(projectID string) project.ProjectRef) gin.HandlerFunc {
	authenticate := p.authenticateUser()
	// The MCP endpoint's DNS-rebinding defense is an edge check: it is made
	// here, against the Origin and Host the client actually sent, not on
	// the Member, which sees the relayed request.
	mcpEdge := piperMCP.OriginHostPolicy{AllowedOrigins: p.cfg.MCP.AllowedOrigins, AllowedHosts: p.cfg.MCP.AllowedHosts}
	return func(c *gin.Context) {
		projectID, rest, api, ok := splitProjectPath(c.Request.URL.Path)
		if !ok {
			c.Abort() // gin writes its default 404
			return
		}
		if authenticate(c); c.IsAborted() {
			return
		}
		if !project.Authorize(c, p.control.Directory, p.cfg.Auth.Authorizer, projectID, security.ProjectRoleViewer) {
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
		ref := refFor(projectContext.ID)
		if projectContext.OwnerMemberID != "" {
			ref.MemberID = projectContext.OwnerMemberID
		}
		if !api || streamedProjectAPI(rest) {
			relayProjectStream(c, owner, auth, ref)
			return
		}
		relayProjectBuffered(c, owner, auth, ref, rest)
	}
}

func relayProjectStream(c *gin.Context, owner projectclient.StreamClient, auth memberclient.AuthContext, ref project.ProjectRef) {
	if err := owner.ServeProjectHTTP(c.Request.Context(), auth, ref, c.Writer, c.Request); err != nil && !c.Writer.Written() {
		status := http.StatusBadGateway
		if errors.Is(err, memberclient.ErrMemberUnavailable) {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{"error": err.Error()})
	}
}

// relayProjectBuffered relays one JSON API request as a buffered
// projectclient.Request. A mutation carries an Idempotency-Key (the
// caller's, or a new one) that the owner records, so a retry with the same
// key replays the first outcome.
func relayProjectBuffered(c *gin.Context, owner projectclient.Client, auth memberclient.AuthContext, ref project.ProjectRef, path string) {
	// The relay buffers the body, so it bounds it like any JSON API body.
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("request body too large (max %d bytes)", maxRequestBodyBytes)})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "read request body failed"})
		return
	}
	headers := make(http.Header)
	// MCP-Protocol-Version and Mcp-Session-Id are forwarded so the MCP
	// endpoint (docs/design/jupyter-mcp-execution.md §12) works the same on
	// every owner: "the Member issues the MCP session ID and Home forwards
	// it as an opaque header".
	for _, name := range []string{"Accept", "Content-Type", "If-Match", "If-None-Match", "Idempotency-Key", "Range", "MCP-Protocol-Version", "Mcp-Session-Id"} {
		if values := c.Request.Header.Values(name); len(values) > 0 {
			headers[name] = append([]string(nil), values...)
		}
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && headers.Get("Idempotency-Key") == "" {
		headers.Set("Idempotency-Key", uuid.NewString())
	}
	if key := headers.Get("Idempotency-Key"); key != "" {
		c.Header("Idempotency-Key", key)
	}
	resp, err := owner.DoProjectRequest(c.Request.Context(), auth, ref, projectclient.Request{
		Method: c.Request.Method, Path: path, RawQuery: c.Request.URL.RawQuery,
		Header: headers, Body: body,
	})
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, memberclient.ErrMemberUnavailable) {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	responseHeader := http.Header(resp.Header)
	for _, name := range []string{"Cache-Control", "Content-Disposition", "Content-Type", "ETag", "Last-Modified", "Location", "X-Total-Count", "Mcp-Session-Id"} {
		for _, value := range responseHeader.Values(name) {
			c.Writer.Header().Add(name, value)
		}
	}
	status := resp.Status
	if status < 100 || status > 599 {
		status = http.StatusBadGateway
	}
	c.Status(status)
	if len(resp.Body) > 0 {
		_, _ = c.Writer.Write(resp.Body)
	}
}

func prometheusHTTPMetrics() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		httpRequests.WithLabelValues(c.Request.Method, route, fmt.Sprintf("%d", c.Writer.Status())).Inc()
		httpDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(started).Seconds())
	}
}

func limitRequestBody(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			max := maxBytes
			// An unmatched path (empty FullPath) on the Home is relayed to the
			// owner, whose router applies each route's own limit; the Home
			// applies only the blob ceiling (the buffered relay bounds what it
			// buffers itself). Elsewhere an unmatched path answers 404 unread.
			if isBlobRoute(c.FullPath()) || c.FullPath() == "" {
				max = maxBlobRequestBodyBytes
			}
			if c.Request.ContentLength > max {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{
					"error": fmt.Sprintf("request body too large (max %d bytes)", max),
				})
				c.Abort()
				return
			}
			if c.Request.Body != nil {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, max)
			}
		}
		c.Next()
	}
}

// Handler returns the control-plane HTTP handler (UI, /api, project proxies)
// for mounting on a caller-owned http.Server (e.g. inside a larger
// application). It serves no workload route; mount WorkloadHandler on the
// address runtime.workload_url points at. An execution-only App has no
// control plane, so its Handler answers 404 for every path.
//
//	mux.Handle("/piper/", http.StripPrefix("/piper", p.Handler(nil)))
func (p *App) Handler(extra http.Handler) http.Handler {
	if p.control == nil {
		return http.NotFoundHandler()
	}
	return p.newRouter(extra, homeRouting{})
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

// metricsAuth accepts only "Authorization: Bearer <server.metrics_token>",
// on both listeners; never a session, a storage token or a project token.
// Without a configured token /metrics is closed.
func (p *App) metricsAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if token := p.cfg.Server.MetricsToken; token != "" {
			if bearer, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer "); ok &&
				subtle.ConstantTimeCompare([]byte(bearer), []byte(token)) == 1 {
				c.Next()
				return
			}
		}
		security.RespondUnauthorized(c, "metrics token required")
	}
}

// StartRun is the exported entry point for creating a run from the HTTP API.
func (p *App) StartRun(ctx context.Context, yaml string, params map[string]any, vars BuiltinVars) (string, error) {
	return p.runs.StartRunFromAPI(ctx, runlifecycle.RunRequest{YAML: yaml, Params: params, Vars: vars})
}

// CancelRun cancels a queued or running run.
func (p *App) CancelRun(ctx context.Context, projectID, runID string) error {
	return p.runs.CancelRun(ctx, projectID, runID)
}

// RerunRun re-executes a run, optionally limiting to failed steps only.
func (p *App) RerunRun(ctx context.Context, projectID, runID string, failedOnly bool) (string, error) {
	return p.runs.RerunRun(ctx, projectID, runID, failedOnly)
}

// RetryStep retries a single failed step within a run.
func (p *App) RetryStep(ctx context.Context, projectID, runID, stepName string) (string, error) {
	return p.runs.RetryStep(ctx, projectID, runID, stepName)
}

// BackfillSchedule creates runs for every cron tick a schedule would have
// fired in [from, to).
func (p *App) BackfillSchedule(ctx context.Context, projectID, id string, from, to time.Time) ([]string, error) {
	return p.runs.BackfillSchedule(ctx, projectID, id, from, to)
}

// metricsCacheTTL bounds how long piperCollector.Collect reuses a
// previously computed run-status/duration snapshot before it issues a fresh
// ListRunsAcrossProjects query. ListRunsAcrossProjects does an unfiltered
// fetch of every run across every project, so without this cache Prometheus
// would trigger that full scan on every single scrape (typically every
// 15-30s) for the life of the server, and any burst of near-simultaneous
// requests (multiple scrapers/retries, or even promhttp's own Register-time
// Describe-by-Collect call racing the Gather-time Collect call within one
// request) would each trigger their own copy of it.
//
// 12s sits below a typical scrape interval's low end (15s), so a single
// slow scrape is never served a snapshot that's stale for a full interval,
// while still being long enough to absorb bursts of near-simultaneous
// requests landing close together.
const metricsCacheTTL = 12 * time.Second

// runMetricsSnapshot holds the pre-computed values piperCollector.Collect
// emits as piper_runs_total / piper_run_duration_seconds. Kept separate
// from the prometheus.Metric plumbing so it can be cached and replayed
// as-is by runSnapshot.
type runMetricsSnapshot struct {
	counts               map[string]int
	totalDurationSeconds float64
	completed            int
}

type piperCollector struct {
	p *App

	// mu guards cached/cachedAt below. prometheus.Collector.Collect must be
	// safe for concurrent calls (Prometheus can scrape concurrently, and a
	// single request already calls Collect twice — once via Register's
	// Describe-by-Collect, once via the real Gather), so the cache
	// read/refresh below is a critical section rather than a bare shared
	// variable.
	mu       sync.Mutex
	cached   runMetricsSnapshot
	cachedAt time.Time
}

func (c *piperCollector) Describe(ch chan<- *prometheus.Desc) {
	prometheus.DescribeByCollect(c, ch)
}

// runSnapshot returns the cached run-status/duration snapshot, refreshing it
// via ListRunsAcrossProjects only when the cache is empty or older than
// metricsCacheTTL. A caller that arrives while a refresh is already in
// flight blocks on mu and then reuses whatever that refresh produced, so a
// burst of concurrent Collect calls still only issues one query.
func (c *piperCollector) runSnapshot(ctx context.Context) (runMetricsSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Since(c.cachedAt) < metricsCacheTTL {
		return c.cached, nil
	}

	runs, err := c.p.runs.ListRunsAcrossProjects(ctx, run.RunFilter{})
	if err != nil {
		// Leave cached/cachedAt untouched: cachedAt is already stale (that's
		// why we're here), so the next Collect call retries immediately
		// instead of being stuck on a failed refresh.
		return runMetricsSnapshot{}, err
	}

	snap := runMetricsSnapshot{counts: map[string]int{}}
	for _, item := range runs {
		snap.counts[item.Status]++
		if item.EndedAt != nil {
			snap.totalDurationSeconds += item.EndedAt.Sub(item.StartedAt).Seconds()
			snap.completed++
		}
	}
	c.cached = snap
	c.cachedAt = time.Now()
	return snap, nil
}

func (c *piperCollector) Collect(ch chan<- prometheus.Metric) {
	snap, err := c.runSnapshot(context.Background())
	if err != nil {
		slog.Error("collect piper metrics", "err", err)
		return
	}
	runDesc := prometheus.NewDesc("piper_runs_total", "Stored Piper runs by status.", []string{"status"}, nil)
	for runStatus, count := range snap.counts {
		ch <- prometheus.MustNewConstMetric(runDesc, prometheus.GaugeValue, float64(count), runStatus)
	}
	durationDesc := prometheus.NewDesc("piper_run_duration_seconds", "Completed Piper run duration.", nil, nil)
	ch <- prometheus.MustNewConstSummary(
		durationDesc,
		uint64(snap.completed),
		snap.totalDurationSeconds,
		map[float64]float64{},
	)
	stats := c.p.queue.Stats()
	ch <- prometheus.MustNewConstMetric(prometheus.NewDesc("piper_queue_runs", "Runs held by the in-memory queue.", nil, nil), prometheus.GaugeValue, float64(stats.Runs))
	taskDesc := prometheus.NewDesc("piper_queue_tasks", "Queued tasks by status.", []string{"status"}, nil)
	ch <- prometheus.MustNewConstMetric(taskDesc, prometheus.GaugeValue, float64(stats.Pending), "pending")
	ch <- prometheus.MustNewConstMetric(taskDesc, prometheus.GaugeValue, float64(stats.Ready), "ready")
	ch <- prometheus.MustNewConstMetric(taskDesc, prometheus.GaugeValue, float64(stats.Running), "running")
}

// newMetricsHandler returns a gin.HandlerFunc bound to one long-lived
// piperCollector, rather than constructing a fresh collector per request as
// before — that would reset runSnapshot's cache on every scrape and defeat
// its purpose. The collector's lifetime is tied to the workload router build
// (WorkloadHandler), which is built once per ServeWorkload or once per
// embedder call to WorkloadHandler.
func (p *App) newMetricsHandler() gin.HandlerFunc {
	collector := &piperCollector{p: p}
	return func(c *gin.Context) {
		registry := prometheus.NewPedanticRegistry()
		if err := registry.Register(collector); err != nil {
			httpx.InternalError(c, err)
			return
		}
		gatherers := prometheus.Gatherers{prometheus.DefaultGatherer, registry}
		promhttp.HandlerFor(gatherers, promhttp.HandlerOpts{}).ServeHTTP(c.Writer, c.Request)
	}
}

// ── piperRunHooks — bridges Hooks into run.RunHooks ──────────────────────────

type piperRunHooks struct {
	p *App
}

func (h *piperRunHooks) BeforeListRuns(ctx context.Context, r *http.Request) (run.RunFilter, error) {
	f, err := h.p.cfg.Hooks.callBeforeListRuns(ctx, r)
	return run.RunFilter{PipelineName: f.PipelineName}, err
}

func (h *piperRunHooks) BeforeCreateRun(ctx context.Context, r *http.Request, yaml string) error {
	return h.p.cfg.Hooks.callBeforeCreateRun(ctx, r, yaml)
}

func (h *piperRunHooks) BeforeGetRun(ctx context.Context, r *http.Request, id string) error {
	return h.p.cfg.Hooks.callBeforeGetRun(ctx, r, id)
}

func (h *piperRunHooks) BeforeGetLogs(ctx context.Context, r *http.Request, runID, step string) error {
	return h.p.cfg.Hooks.callBeforeGetLogs(ctx, r, runID, step)
}

// ── piperArtifacts — a run's artifacts in the store ──────────────────────────

type piperArtifacts struct {
	p *App
}

func (a *piperArtifacts) List(ctx context.Context, projectID, runID string) ([]any, error) {
	if objectkey.CheckSegment(projectID) != nil || objectkey.CheckSegment(runID) != nil {
		return nil, memberclient.ErrRunNotFound
	}
	result, err := listArtifactsStore(ctx, a.p.store, projectID, runID)
	if err != nil {
		return nil, err
	}

	// Enrich artifact entries with viewer type hints from the pipeline YAML.
	typeHints := a.artifactTypeHints(ctx, projectID, runID)
	for i := range result {
		for j := range result[i].Artifacts {
			key := result[i].Step + "/" + result[i].Artifacts[j].Name
			if t, ok := typeHints[key]; ok {
				result[i].Artifacts[j].Type = t
			}
		}
	}

	out := make([]any, len(result))
	for i, v := range result {
		out[i] = v
	}
	return out, nil
}

// artifactTypeHints parses the run's stored pipeline YAML and returns a map of
// "stepName/artifactName" → viewer type for all outputs that declare a type.
func (a *piperArtifacts) artifactTypeHints(ctx context.Context, projectID, runID string) map[string]string {
	r, err := a.p.repos.Run.Get(ctx, projectID, runID)
	if err != nil || r == nil || r.PipelineYAML == "" {
		return nil
	}
	pl, err := a.p.Parse([]byte(r.PipelineYAML))
	if err != nil {
		return nil
	}
	hints := make(map[string]string)
	for _, step := range pl.Spec.Steps {
		for _, out := range step.Outputs {
			if out.Type != "" {
				hints[step.Name+"/"+out.Name] = out.Type
			}
		}
	}
	return hints
}

// ServeDownload streams one file of a run artifact of projectID. The
// project is part of the key, so another project's run id finds nothing
// here; callers check the run first (localMemberClient.ServeArtifact).
func (a *piperArtifacts) ServeDownload(w http.ResponseWriter, r *http.Request, projectID, runID, step, rest string) {
	for _, seg := range []string{projectID, runID, step} {
		if objectkey.CheckSegment(seg) != nil {
			http.Error(w, "artifact not found", http.StatusNotFound)
			return
		}
	}
	if containsDotDot(rest) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	artifactName, _, _ := strings.Cut(rest, "/")
	if objectkey.CheckSegment(artifactName) != nil {
		http.Error(w, "artifact not found", http.StatusNotFound)
		return
	}
	downloadArtifactStore(w, r, a.p.store, projectID, runID, step, rest)
}
