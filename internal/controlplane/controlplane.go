// Package controlplane is the control plane's composition root: users and
// auth, the project directory and membership, the federation directory, the
// UI and /api, and the one relay that carries every other project request
// to the owning Member (docs/design/control-execution-split.md §1). It
// reaches the execution plane only through the Member boundary
// (membertunnel.Transport); it imports no execution-plane package
// (scripts/check-plane-imports.sh).
package controlplane

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
	"github.com/loykin/dbstore"

	"github.com/loykin/piper/internal/federation"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/retention"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/settings"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
)

// DefaultHTTPAddr is the control listener's bind address (server.http_addr)
// when none is configured.
const DefaultHTTPAddr = ":8080"

// Config is the control plane's configuration.
type Config struct {
	// OutputDir is the data directory; the control database's SQLite file
	// defaults to <OutputDir>/control.db.
	OutputDir string
	// DB is the control database (project directory, users, sessions,
	// memberships, federation).
	DB store.DBConfig
	// Auth composes authentication and authorization capabilities.
	// Trusted mode must be enabled explicitly.
	Auth AuthConfig
	// Middleware wraps the control listener's handler (Serve): CORS, rate
	// limiting, request logging, etc. The first entry is the outermost.
	Middleware []func(http.Handler) http.Handler
	// Addr is the control listener's bind address (UI and /api;
	// DefaultHTTPAddr when empty). Workload routes are not served here.
	Addr string
	// MetricsToken is the only bearer token the control listener's /metrics
	// accepts. Without it /metrics is closed.
	MetricsToken string
	TLS          httpx.TLSConfig
	// MCPAllowedOrigins and MCPAllowedHosts are the MCP endpoint's
	// DNS-rebinding defense (mcp.allowed_origins, mcp.allowed_hosts). The
	// Home checks them on its MCP route, against the request the client
	// sent (docs/design/control-execution-split.md §7). A request with no
	// Origin header always passes; one that carries an Origin must match
	// exactly, so empty AllowedOrigins admits no browser origin. Empty
	// AllowedHosts accepts any Host.
	MCPAllowedOrigins []string
	MCPAllowedHosts   []string
	// AuditTTL is how long audit records are kept; 0 is forever.
	AuditTTL time.Duration
	// Settings is what the config file says for this plane, to show (App.Describe).
	Settings settings.Sheet
}

// LoginModeNone is Capabilities.login_mode without login routes; a
// provider reports auth.LoginModePassword or auth.LoginModeRedirect.
const LoginModeNone = ""

// LoginRouteProvider registers the login/session endpoints for an auth scheme.
// OIDC and host-application integrations can provide their own routes.
type LoginRouteProvider interface {
	RegisterPublicRoutes(rg *gin.RouterGroup)
	RegisterAuthenticatedRoutes(rg *gin.RouterGroup)
	LoginMode() string
	LoginURL() string
	// SignUp reports whether the provider registers POST /api/auth/signup.
	SignUp() bool
}

// AuthConfig composes independent authentication and identity capabilities.
type AuthConfig struct {
	// Trusted explicitly enables no-auth mode. It cannot be combined with
	// authentication or authorization capabilities.
	Trusted bool

	LoginRoutes          LoginRouteProvider
	Authenticator        security.Authenticator
	Authorizer           security.Authorizer
	UserDirectory        security.UserDirectory
	UserManager          security.UserManager
	ProjectMemberManager security.ProjectMemberManager
	// AgentAuthenticator authenticates agent tokens, on the MCP route only;
	// AgentTokenManager serves the agent token API. Both are optional, and
	// the manager needs the authenticator.
	AgentAuthenticator security.AgentAuthenticator
	AgentTokenManager  security.AgentTokenManager

	// Factory creates capabilities after the control plane has opened its
	// database (AuthDependencies).
	Factory AuthFactory
}

// AuthDependencies is the control plane's database, over which an auth
// factory builds its user, session and membership repositories.
type AuthDependencies struct {
	DB            *sql.DB
	Driver        string
	SecureCookies bool
	Executor      *dbstore.Executor[*sqlx.DB]
}

type AuthFactory func(AuthDependencies) (AuthConfig, error)

// Validate checks the auth composition and the database block.
func (c Config) Validate() error {
	hasCapabilities := c.Auth.LoginRoutes != nil ||
		c.Auth.Authenticator != nil ||
		c.Auth.Authorizer != nil ||
		c.Auth.UserDirectory != nil ||
		c.Auth.UserManager != nil ||
		c.Auth.ProjectMemberManager != nil ||
		c.Auth.AgentAuthenticator != nil ||
		c.Auth.AgentTokenManager != nil
	if c.Auth.Factory != nil && hasCapabilities {
		return fmt.Errorf("auth capabilities and factory are mutually exclusive")
	}
	if c.Auth.Trusted && (c.Auth.Factory != nil || hasCapabilities) {
		return fmt.Errorf("trusted auth mode cannot be combined with auth capabilities")
	}
	if !c.Auth.Trusted && c.Auth.Factory == nil {
		if c.Auth.Authenticator == nil {
			return fmt.Errorf("auth authenticator is required outside trusted mode")
		}
		if c.Auth.Authorizer == nil {
			return fmt.Errorf("auth authorizer is required outside trusted mode")
		}
	}
	if c.Auth.UserManager != nil && c.Auth.UserDirectory == nil {
		return fmt.Errorf("auth user directory is required when user manager is configured")
	}
	if c.Auth.AgentTokenManager != nil && c.Auth.AgentAuthenticator == nil {
		return fmt.Errorf("auth agent authenticator is required when agent token manager is configured")
	}
	switch c.DB.Driver {
	case "", "sqlite":
		if c.DB.DSN != "" {
			return fmt.Errorf("db.control.dsn is only valid with driver postgres")
		}
	case "postgres":
		if c.DB.DSN == "" {
			return fmt.Errorf("db.control.dsn is required for postgres")
		}
		if c.DB.Path != "" {
			return fmt.Errorf("db.control.path is only valid with driver sqlite")
		}
	default:
		return fmt.Errorf("db.control.driver must be sqlite or postgres")
	}
	if c.TLS.Enabled && (c.TLS.CertFile == "" || c.TLS.KeyFile == "") {
		return fmt.Errorf("server.tls enabled but cert_file or key_file is not set")
	}
	return nil
}

// App is the control plane: the control database, the auth capabilities and
// the federation directory. Its router (Handler) mounts only control-plane
// routes and relays everything a project owner serves.
type App struct {
	cfg        Config
	repos      *controlstore.Repos
	federation *federation.Service
	retention  *retention.Runner
	stop       context.CancelFunc
	stopped    chan struct{}
}

// New opens the control database and builds the auth capabilities.
func New(cfg Config) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.OutputDir == "" {
		cfg.OutputDir = "./piper-outputs"
	}
	if abs, err := filepath.Abs(cfg.OutputDir); err != nil {
		return nil, fmt.Errorf("resolve output dir: %w", err)
	} else {
		cfg.OutputDir = abs
	}
	if err := os.MkdirAll(cfg.OutputDir, 0755); err != nil {
		return nil, fmt.Errorf("create output dir: %w", err)
	}
	dbCfg := cfg.DB
	if (dbCfg.Driver == "" || dbCfg.Driver == "sqlite") && dbCfg.Path == "" {
		dbCfg.Path = filepath.Join(cfg.OutputDir, "control.db")
	}
	repos, err := controlstore.Open(dbCfg)
	if err != nil {
		return nil, fmt.Errorf("open control store: %w", err)
	}
	if cfg.Auth.Factory != nil {
		authConfig, err := cfg.Auth.Factory(AuthDependencies{
			DB:            repos.DB(),
			Driver:        repos.Driver(),
			SecureCookies: cfg.TLS.Enabled,
			Executor:      repos.Executor(),
		})
		if err != nil {
			_ = repos.Close()
			return nil, fmt.Errorf("create auth capabilities: %w", err)
		}
		if authConfig.Factory != nil {
			_ = repos.Close()
			return nil, fmt.Errorf("create auth capabilities: nested factory is not allowed")
		}
		cfg.Auth = authConfig
		if err := cfg.Validate(); err != nil {
			_ = repos.Close()
			return nil, err
		}
	}
	jobs := append(repos.RecordJobs(cfg.AuditTTL, controlstore.Audit()), retention.Step("database_bytes", repos.ReleaseSpace))
	ctx, stop := context.WithCancel(context.Background())
	a := &App{cfg: cfg, repos: repos, federation: federation.NewService(repos.Federation), retention: retention.NewRunner(jobs...), stop: stop, stopped: make(chan struct{})}
	go func() {
		defer close(a.stopped)
		a.retention.Loop(ctx)
	}()
	return a, nil
}

// Close stops the background work and closes the control database.
func (a *App) Close() error {
	a.stop()
	<-a.stopped
	return a.repos.Close()
}

// EnsureDefaultProject seeds the default project of a Home with a Local
// Member: the Local Member's own row first (CreateProject over the
// in-process transport, the same call POST /projects makes), then the
// directory entry owned by member-local. A Home without a Local Member
// starts with an empty directory and never calls it.
func (a *App) EnsureDefaultProject(ctx context.Context, homeID string, local membertunnel.Transport) error {
	ref := project.ProjectRef{HomeID: refHomeID(homeID), MemberID: project.LocalMemberID, ProjectID: project.DefaultID}
	if err := local.CreateProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, ref); err != nil {
		return err
	}
	existing, err := a.repos.Directory.Get(ctx, project.DefaultID)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}
	return a.repos.Directory.Create(ctx, &project.Project{
		ID:            project.DefaultID,
		Name:          "Default",
		Description:   "Default project",
		OwnerMemberID: project.LocalMemberID,
	})
}

// SyncFederationMembers reconciles the Home's non-secret Member directory
// with the configured enrollment identities. Previously configured Members
// remain as disabled history records.
func (a *App) SyncFederationMembers(ctx context.Context, homeID string, memberIDs []string) error {
	return a.federation.SyncMembers(ctx, homeID, memberIDs)
}

// RecordFederationMemberConnection appends a Member's connection audit
// event. The connection state itself is the tunnel server's.
func (a *App) RecordFederationMemberConnection(ctx context.Context, homeID, memberID string, connected bool) error {
	return a.federation.RecordMemberConnection(ctx, homeID, memberID, connected)
}

// refHomeID is the Home id delegations are bound to: homeID, or
// project.LocalHomeID for a Home without federation routes.
func refHomeID(homeID string) string {
	if homeID == "" {
		return project.LocalHomeID
	}
	return homeID
}
