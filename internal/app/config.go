package app

import (
	"net/http"
	"time"

	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/outbound"
	"github.com/loykin/piper/internal/settings"
	"github.com/loykin/piper/internal/store"
)

// Runtime types for Config.Runtime.Type.
const (
	RuntimeK8s       = execplane.RuntimeK8s
	RuntimeDocker    = execplane.RuntimeDocker
	RuntimeBaremetal = execplane.RuntimeBaremetal
)

// Config is the configuration of one Piper process: the control plane's
// part, the execution plane's part, and the few settings both use
// (output_dir, server.metrics_token, server.tls). New hands each plane only
// its own part (controlConfig, execConfig;
// docs/design/control-execution-split.md §4). The plane-owned types are
// defined next to their owner.
type Config struct {
	// OutputDir is the data directory of both planes; each plane's SQLite
	// database defaults to a file under it.
	OutputDir string `yaml:"output_dir"   mapstructure:"output_dir"`
	// DB selects each plane's database: one block per plane. Each plane
	// opens only its own and never receives the other's handle.
	DB DBConfig `yaml:"db" mapstructure:"db"`

	// Auth composes authentication and authorization capabilities
	// (control plane). Trusted mode must be enabled explicitly.
	Auth controlplane.AuthConfig `yaml:"-" mapstructure:"-"`

	// Middleware wraps the control listener's handler (Serve): CORS, rate
	// limiting, request logging, etc. The first entry is the outermost.
	Middleware []func(http.Handler) http.Handler `yaml:"-" mapstructure:"-"`

	// Hooks are the run API and run lifecycle extension points (execution
	// plane). nil fields are no-ops.
	Hooks execplane.Hooks `yaml:"-" mapstructure:"-"`

	// Storage selects the artifact store backend.
	// When empty, falls back to the built-in file server.
	Storage execplane.StorageConfig `yaml:"storage" mapstructure:"storage"`

	// Stats controls retention and external backends for run logs and
	// metrics. Empty backend URLs use the execution database.
	Stats execplane.StatsConfig `yaml:"stats" mapstructure:"stats"`

	// Server holds both planes' listener settings and secrets.
	Server ServerConfig `yaml:"server" mapstructure:"server"`

	// Retention controls automatic cleanup. Zero values disable cleanup.
	Retention execplane.RetentionConfig `yaml:"retention" mapstructure:"retention"`
	// AuditTTL is how long sign-ins and federation events are kept
	// (controlstore.Audit); 0 is forever. Control plane.
	AuditTTL time.Duration `yaml:"audit_ttl" mapstructure:"audit_ttl"`

	// ControlSettings and ExecutionSettings are what the config file says for
	// each plane, to show; an embedding program may leave them empty.
	ControlSettings   settings.Sheet `yaml:"-" mapstructure:"-"`
	ExecutionSettings settings.Sheet `yaml:"-" mapstructure:"-"`

	// Queue controls the run/step retry and restart-recovery policy.
	Queue execplane.QueueConfig `yaml:"queue" mapstructure:"queue"`

	// Schedule controls cron/once scheduling behavior.
	Schedule execplane.ScheduleConfig `yaml:"schedule" mapstructure:"schedule"`

	// Notebook configures direct-runtime workspace and port allocation.
	Notebook execplane.NotebookRuntimeConfig `yaml:"notebook" mapstructure:"notebook"`

	// NotebookExecution configures Jupyter kernel execution policy and limits.
	NotebookExecution execplane.NotebookExecutionConfig `yaml:"notebook_execution" mapstructure:"notebook_execution"`

	// Runtime selects the execution plane's runtime. Empty means this
	// process runs no execution plane: a control-plane-only Home, whose
	// projects are all owned by remote Members.
	Runtime execplane.RuntimeConfig `yaml:"runtime" mapstructure:"runtime"`

	// Integrations configures external system export adapters (MLflow
	// today — docs/design/mlflow-tracking-adapter.md).
	Integrations execplane.IntegrationsConfig `yaml:"integrations" mapstructure:"integrations"`

	// Outbound decides which user-entered URLs the server may call: webhook
	// and Slack alert destinations and MLflow tracking URIs. Execution
	// plane.
	Outbound outbound.Policy `yaml:"outbound" mapstructure:"outbound"`

	// MCP configures the project-scoped MCP endpoint, which every execution
	// plane serves: SessionTTL belongs to the execution plane, the
	// Origin/Host allowlists to the control plane's edge check.
	MCP MCPConfig `yaml:"mcp" mapstructure:"mcp"`
}

// DBConfig holds one database block per plane.
type DBConfig struct {
	// Control is the control plane's database (project directory, users,
	// sessions, memberships, federation). SQLite default:
	// <output_dir>/control.db.
	Control store.DBConfig `yaml:"control" mapstructure:"control"`
	// Execution is the execution plane's database (projects, runs,
	// notebooks, services, uploads, templates, statistics, …). SQLite
	// default: <output_dir>/execution.db.
	Execution store.DBConfig `yaml:"execution" mapstructure:"execution"`
}

// ServerConfig holds the listeners and secrets of both planes.
type ServerConfig struct {
	// Addr is the control listener's bind address (UI and /api;
	// controlplane.DefaultHTTPAddr when empty). Control plane.
	Addr string `yaml:"addr"                   mapstructure:"addr"`
	// WorkloadKey is the HMAC key of project tokens (internal/access), which
	// docker and k8s workloads present to /store. Execution plane.
	WorkloadKey string `yaml:"workload_key"           mapstructure:"workload_key"`
	// MetricsToken is the only bearer token /metrics accepts, on every
	// listener. Without it /metrics is closed.
	MetricsToken string `yaml:"metrics_token"          mapstructure:"metrics_token"`
	// SecretEncryptionKey encrypts credentials. Execution plane.
	SecretEncryptionKey string `yaml:"secret_encryption_key"  mapstructure:"secret_encryption_key"`
	// AllowInsecureDevKey permits a built-in credential key for local
	// development. Execution plane.
	AllowInsecureDevKey bool `yaml:"allow_insecure_dev_key" mapstructure:"allow_insecure_dev_key"`
	// TLS is one certificate per installation, used by every listener.
	TLS httpx.TLSConfig `yaml:"tls"                    mapstructure:"tls"`
}

// MCPConfig configures the MCP endpoint (docs/design/jupyter-mcp-execution.md
// §8, §15; docs/design/mcp-access-tokens.md).
type MCPConfig struct {
	// AllowedOrigins is the DNS-rebinding-defense Origin allowlist, checked
	// by the Home at its edge on every …/mcp request. A request with no
	// Origin header passes; one with an Origin must match exactly, so an
	// empty list admits no browser origin. Control plane.
	AllowedOrigins []string `yaml:"allowed_origins" mapstructure:"allowed_origins"`
	// AllowedHosts, when non-empty, restricts the inbound Host header to an
	// exact allowlist match. Control plane.
	AllowedHosts []string `yaml:"allowed_hosts" mapstructure:"allowed_hosts"`
	// SessionTTL bounds how long an issued Mcp-Session-Id stays valid
	// without use. Execution plane.
	SessionTTL time.Duration `yaml:"session_ttl" mapstructure:"session_ttl"`
}

// DefaultConfig returns the configuration New fills empty fields from.
func DefaultConfig() Config {
	def := execplane.DefaultConfig()
	return Config{
		OutputDir:         def.OutputDir,
		Auth:              controlplane.AuthConfig{Trusted: true},
		Server:            ServerConfig{Addr: controlplane.DefaultHTTPAddr},
		Stats:             def.Stats,
		Schedule:          def.Schedule,
		Runtime:           def.Runtime,
		Integrations:      def.Integrations,
		NotebookExecution: def.NotebookExecution,
		MCP:               MCPConfig{SessionTTL: def.MCP.SessionTTL},
	}
}

// HasExecutionPlane reports whether this configuration runs an execution
// plane: runtime.type is set.
func (c Config) HasExecutionPlane() bool { return c.Runtime.Type != "" }

// controlConfig is the control plane's part of c.
func (c Config) controlConfig() controlplane.Config {
	return controlplane.Config{
		OutputDir:         c.OutputDir,
		DB:                c.DB.Control,
		Auth:              c.Auth,
		Middleware:        c.Middleware,
		Addr:              c.Server.Addr,
		MetricsToken:      c.Server.MetricsToken,
		TLS:               c.Server.TLS,
		MCPAllowedOrigins: c.MCP.AllowedOrigins,
		MCPAllowedHosts:   c.MCP.AllowedHosts,
		AuditTTL:          c.AuditTTL,
		Settings:          c.ControlSettings,
	}
}

// execConfig is the execution plane's part of c.
func (c Config) execConfig() execplane.Config {
	return execplane.Config{
		OutputDir: c.OutputDir,
		DB:        c.DB.Execution,
		Hooks:     c.Hooks,
		Storage:   c.Storage,
		Stats:     c.Stats,
		Server: execplane.ServerConfig{
			WorkloadKey:         c.Server.WorkloadKey,
			MetricsToken:        c.Server.MetricsToken,
			SecretEncryptionKey: c.Server.SecretEncryptionKey,
			AllowInsecureDevKey: c.Server.AllowInsecureDevKey,
			TLS:                 c.Server.TLS,
		},
		Retention:         c.Retention,
		Queue:             c.Queue,
		Schedule:          c.Schedule,
		Notebook:          c.Notebook,
		NotebookExecution: c.NotebookExecution,
		Runtime:           c.Runtime,
		Integrations:      c.Integrations,
		Outbound:          c.Outbound,
		MCP:               execplane.MCPConfig{SessionTTL: c.MCP.SessionTTL},
		Settings:          c.ExecutionSettings,
	}
}
