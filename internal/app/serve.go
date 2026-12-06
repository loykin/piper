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
	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/runlifecycle"
	"github.com/loykin/piper/internal/ui"
	"github.com/loykin/piper/pkg/credential"
	"github.com/loykin/piper/pkg/federation"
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
// Matched by suffix because the same handlers are mounted under different
// prefixes: the store route on the workload router, and ".../uploads" (create)
// both on the main engine (behind /api/projects/:project_id) and on the
// Member tunnel's own router (behind /projects/:project_id, no /api prefix).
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

	// Member overrides the in-process Local Member for Run-domain requests.
	// ProjectRef must also be set when requests may target remote Members.
	Member memberclient.Client

	// ProjectRef resolves a Home project ID to its execution owner.
	ProjectRef func(projectID string) project.ProjectRef

	// ProjectOwner validates the Owner Member selected when creating a Home
	// project. Nil keeps standalone behavior (Local Member ownership).
	ProjectOwner project.OwnerResolver

	// ProjectMember relays non-Run Member-owned Project APIs. Run keeps its
	// typed Member contract; streaming proxy routes use a separate channel.
	ProjectMember projectclient.Client

	// HomeID enables Home-owned federation directory endpoints. Empty keeps
	// embedded/standalone servers free of federation control-plane routes.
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
	handler := p.newRouterWithFederation(opt.Extra, opt.Member, opt.ProjectMember, opt.ProjectRef, opt.ProjectOwner, opt.HomeID)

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

// newRouter builds the Gin router wired with all domain handlers.
func (p *App) newRouter(extra http.Handler) http.Handler {
	return p.newRouterWithMember(extra, nil, nil)
}

func (p *App) newRouterWithMember(extra http.Handler, member memberclient.Client, projectRef func(string) project.ProjectRef) http.Handler {
	return p.newRouterWithFederation(extra, member, nil, projectRef, nil, "")
}

func (p *App) newRouterWithFederation(extra http.Handler, member memberclient.Client, projectMember projectclient.Client, projectRef func(string) project.ProjectRef, projectOwner project.OwnerResolver, homeID string) http.Handler {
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

	userAPI := r.Group("/api", p.authenticateUser())
	p.registerAuthRoutes(r, userAPI)
	p.registerAdminRoutes(userAPI)
	if member == nil {
		member = NewLocalMemberClient(p)
	}
	if projectRef == nil {
		projectRef = project.LocalRef
	}

	// Project management — logged-in users can list; create/delete is system-admin.
	var projectCreator project.Creator
	if homeID != "" {
		projectCreator = func(ctx context.Context, value *project.Project, actorID string) error {
			return p.federationSvc.CreateProject(ctx, homeID, value, actorID)
		}
	}
	projectHandler := project.NewHandlerWithDirectory(p.control.Directory, p.cfg.Auth.Authorizer, projectOwner, projectCreator)
	projectHandler.WithBeforeCreate(func(ctx context.Context, value *project.Project) error {
		// The owner creates its own projects row before the directory entry
		// is written (memberclient.Client.CreateProject). An unreachable
		// owner fails the call, so the create answers 503 and nothing is
		// written on the Home.
		ref := projectRef(value.ID)
		ref.MemberID = value.OwnerMemberID
		return member.CreateProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin, IssuedAt: time.Now()}, ref)
	})
	projectHandler.WithBeforeDelete(func(ctx context.Context, value *project.Project) error {
		// The owner deletes everything it owns, including its own projects
		// row (memberclient.Client.DeleteProject); the handler then deletes
		// the Home's directory entry, a row of another table in another
		// database. An unreachable Member fails the call, so the delete
		// aborts with 503.
		ref := projectRef(value.ID)
		if value.OwnerMemberID != "" {
			ref.MemberID = value.OwnerMemberID
		}
		return member.DeleteProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin, IssuedAt: time.Now()}, ref)
	})
	projectHandler.RegisterRoutes(userAPI)
	if homeID != "" {
		federation.NewHandler(p.control.Federation, homeID, p.cfg.Auth.Authorizer).RegisterRoutes(userAPI.Group("/system"))
	}
	projectAPI := userAPI.Group("/projects/:project_id", project.Require(p.control.Directory, p.cfg.Auth.Authorizer, security.ProjectRoleViewer))
	// System-scoped credentials (e.g. the artifact-storage s3 credential).
	credential.NewHandler(p.credentials).RegisterRoutes(userAPI.Group("/system", p.requireSystemAdmin(), project.SystemContext()))

	// Run domain — Home reaches Member only through memberclient.Client
	// (docs/design/federation.md); for the single-install case that Member is
	// in-process (NewLocalMemberClient).
	runHandler := run.NewHandler(run.HandlerDeps{
		Member:     member,
		ProjectRef: projectRef,
		Hooks:      &piperRunHooks{p: p},
	})
	runHandler.RegisterRoutes(projectAPI)

	// Every route registered by the Member-owned composition root is relayed
	// for a remotely owned Project. Keeping the middleware on this group makes
	// routing fail closed: a newly added Member API cannot silently fall through
	// to Home merely because somebody forgot to extend a path allowlist.
	memberProjectAPI := projectAPI.Group("", relayRemoteProject(projectMember, projectRef))
	// Uploads get their own sibling group relayed through the streaming path
	// (relayRemoteProjectHTTP) instead of memberProjectAPI's buffered one —
	// see registerMemberProjectRoutes' doc comment for why.
	uploadRelayAPI := projectAPI.Group("", relayRemoteProjectHTTP(projectMember, projectRef))
	p.registerUploadRoutes(uploadRelayAPI)
	memberHandlers := p.registerMemberProjectRoutes(memberProjectAPI, func(ctx context.Context, templateVersionID string, params map[string]any) (string, error) {
		projectContext, _ := project.FromContext(ctx)
		auth := memberclient.AuthContext{Role: projectContext.Role, IssuedAt: time.Now()}
		if identity, ok := security.IdentityFromContext(ctx); ok && identity != nil {
			auth.ActorID = identity.ID
		}
		ref := projectRef(projectContext.ID)
		if projectContext.OwnerMemberID != "" {
			ref.MemberID = projectContext.OwnerMemberID
		}
		resp, err := member.SubmitRun(ctx, auth, ref, memberclient.SubmitRunRequest{
			IdempotencyKey: uuid.NewString(), TemplateVersionID: templateVersionID, Params: params,
		})
		return resp.RunID, err
	}, func(ctx context.Context, templateVersionID, experiment string, trials []map[string]any) ([]string, error) {
		projectContext, _ := project.FromContext(ctx)
		auth := memberclient.AuthContext{Role: projectContext.Role, IssuedAt: time.Now()}
		if identity, ok := security.IdentityFromContext(ctx); ok && identity != nil {
			auth.ActorID = identity.ID
		}
		ref := projectRef(projectContext.ID)
		if projectContext.OwnerMemberID != "" {
			ref.MemberID = projectContext.OwnerMemberID
		}
		runs := make([]memberclient.SweepTrial, 0, len(trials))
		for _, params := range trials {
			runs = append(runs, memberclient.SweepTrial{Params: params})
		}
		resp, err := member.SubmitSweep(ctx, auth, ref, memberclient.SubmitSweepRequest{TemplateVersionID: templateVersionID, Experiment: experiment, Runs: runs})
		return resp.RunIDs, err
	})
	proxyAPI := r.Group("/projects/:project_id", p.authenticateUser(), project.Require(p.control.Directory, p.cfg.Auth.Authorizer, security.ProjectRoleViewer), relayRemoteProjectHTTP(projectMember, projectRef))
	memberHandlers.serving.RegisterProxyRoutes(proxyAPI)
	memberHandlers.notebook.RegisterProxyRoutes(proxyAPI)
	memberHandlers.viewer.RegisterProxyRoutes(proxyAPI)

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

	r.GET("/events", p.authenticateUser(), p.eventsHandler) // filtered by project_id param; see eventsHandler

	// SPA — served under /ui/; root redirects for convenience
	r.GET("/", func(c *gin.Context) { c.Redirect(http.StatusFound, "/ui/") })
	r.GET("/ui", func(c *gin.Context) { c.Redirect(http.StatusMovedPermanently, "/ui/") })
	r.GET("/ui/*filepath", gin.WrapH(http.StripPrefix("/ui", ui.Handler())))

	return r
}

func registerHealth(r gin.IRoutes) {
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
}

func relayRemoteProjectHTTP(client projectclient.Client, resolveRef func(string) project.ProjectRef) gin.HandlerFunc {
	return func(c *gin.Context) {
		projectContext, _ := project.FromContext(c.Request.Context())
		if client == nil || resolveRef == nil || projectContext.OwnerMemberID == "" || projectContext.OwnerMemberID == project.LocalMemberID {
			c.Next()
			return
		}
		stream, ok := client.(projectclient.StreamClient)
		if !ok {
			c.JSON(http.StatusBadGateway, gin.H{"error": "remote Member has no HTTP stream"})
			c.Abort()
			return
		}
		auth := memberclient.AuthContext{Role: projectContext.Role}
		if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
			auth.ActorID = identity.ID
		}
		ref := resolveRef(projectContext.ID)
		ref.MemberID = projectContext.OwnerMemberID
		if err := stream.ServeProjectHTTP(c.Request.Context(), auth, ref, c.Writer, c.Request); err != nil && !c.Writer.Written() {
			status := http.StatusBadGateway
			if errors.Is(err, memberclient.ErrMemberUnavailable) {
				status = http.StatusServiceUnavailable
			}
			c.JSON(status, gin.H{"error": err.Error()})
		}
		c.Abort()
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
			if isBlobRoute(c.FullPath()) {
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

func relayRemoteProject(client projectclient.Client, resolveRef func(string) project.ProjectRef) gin.HandlerFunc {
	return func(c *gin.Context) {
		if client == nil || resolveRef == nil {
			c.Next()
			return
		}
		projectContext, _ := project.FromContext(c.Request.Context())
		if projectContext.OwnerMemberID == "" || projectContext.OwnerMemberID == project.LocalMemberID {
			c.Next()
			return
		}
		path := strings.TrimPrefix(c.Request.URL.Path, "/api/projects/"+projectContext.ID)
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "read request body failed"})
			c.Abort()
			return
		}
		headers := make(http.Header)
		// MCP-Protocol-Version, Mcp-Session-Id, and Origin are forwarded so
		// docs/design/jupyter-mcp-execution.md §12's MCP endpoint works the same
		// way across a remote Member as it does for a Local Member's
		// in-process path (which never goes through this relay at all,
		// since the request/response cycle is shared in-process — see this
		// function's early c.Next() branch above): "the Member issues the MCP
		// session ID and Home forwards it as an opaque header".
		for _, name := range []string{"Accept", "Content-Type", "If-Match", "If-None-Match", "Idempotency-Key", "Range", "MCP-Protocol-Version", "Mcp-Session-Id", "Origin"} {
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
		auth := memberclient.AuthContext{Role: projectContext.Role, IssuedAt: time.Now()}
		if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
			auth.ActorID = identity.ID
		}
		ref := resolveRef(projectContext.ID)
		ref.MemberID = projectContext.OwnerMemberID
		resp, err := client.DoProjectRequest(c.Request.Context(), auth, ref, projectclient.Request{
			Method: c.Request.Method, Path: path, RawQuery: c.Request.URL.RawQuery,
			Header: headers, Body: body,
		})
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, memberclient.ErrMemberUnavailable) {
				status = http.StatusServiceUnavailable
			}
			c.JSON(status, gin.H{"error": err.Error()})
			c.Abort()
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
		c.Abort()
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
	return p.newRouter(extra)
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

func (p *App) eventsHandler(c *gin.Context) {
	// ?project_id=xxx filters to events scoped to that project plus infra events.
	// Without project_id only system admins receive all events.
	filterProject := strings.TrimSpace(c.Query("project_id"))

	if p.cfg.Auth.Authorizer != nil {
		identity, _ := security.IdentityFromContext(c.Request.Context())
		if identity == nil {
			security.RespondUnauthorized(c, "")
			return
		}
		if filterProject != "" {
			// Verify caller can access the requested project.
			role, err := p.cfg.Auth.Authorizer.ProjectRole(c.Request.Context(), identity, filterProject)
			if err != nil || role < security.ProjectRoleViewer {
				security.RespondForbidden(c, "forbidden")
				return
			}
		} else {
			// No project filter → require system admin to avoid info leak.
			if err := p.cfg.Auth.Authorizer.AuthorizeSystem(c.Request.Context(), identity); err != nil {
				security.RespondForbidden(c, "system admin required for global event stream")
				return
			}
		}
	}

	events, cancel := p.events.Subscribe()
	defer cancel()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	c.Stream(func(w io.Writer) bool {
		select {
		case <-c.Request.Context().Done():
			return false
		case ev := <-events:
			if filterProject != "" {
				// Project-scoped stream: deliver only events for this project.
				// Infra events (ProjectID=="") are infrastructure-level and must not
				// leak to project users — they are available on the unfiltered stream.
				if ev.ProjectID != filterProject {
					return true
				}
			}
			_, _ = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, event.Encode(ev))
			return true
		}
	})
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
