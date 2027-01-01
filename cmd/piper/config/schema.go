package config

import (
	"time"

	"github.com/loykin/piper/internal/outbound"
)

type RootConfig struct {
	Version           int                     `mapstructure:"version" yaml:"version"`
	Log               LogConfig               `mapstructure:"log" yaml:"log"`
	Storage           StorageConfig           `mapstructure:"storage" yaml:"storage"`
	Stats             StatsConfig             `mapstructure:"stats" yaml:"stats"`
	Server            ServerConfig            `mapstructure:"server" yaml:"server"`
	Runtime           RuntimeConfig           `mapstructure:"runtime" yaml:"runtime"`
	Notebook          NotebookConfig          `mapstructure:"notebook" yaml:"notebook"`
	NotebookExecution NotebookExecutionConfig `mapstructure:"notebook_execution" yaml:"notebook_execution"`
	Integrations      IntegrationsConfig      `mapstructure:"integrations" yaml:"integrations"`
	Outbound          outbound.Policy         `mapstructure:"outbound" yaml:"outbound"`
	MCP               MCPConfig               `mapstructure:"mcp" yaml:"mcp"`
	Deployment        DeploymentConfig        `mapstructure:"deployment" yaml:"deployment"`
	Home              HomeConfig              `mapstructure:"home" yaml:"home"`
}

// NotebookConfig configures the notebook direct-runtime workspace layout.
// Only meaningful when runtime.type is docker or baremetal (K8s notebooks
// use a PVC and a fixed in-pod port instead).
type NotebookConfig struct {
	NotebooksRoot string `mapstructure:"notebooks_root" yaml:"notebooks_root"`
	PortRange     string `mapstructure:"port_range" yaml:"port_range"`
}

type NotebookExecutionConfig struct {
	MCPPolicy             string        `mapstructure:"mcp_policy" yaml:"mcp_policy"`
	MaxRunningPerNotebook int           `mapstructure:"max_running_per_notebook" yaml:"max_running_per_notebook"`
	MaxQueuedPerProject   int           `mapstructure:"max_queued_per_project" yaml:"max_queued_per_project"`
	CellTimeout           time.Duration `mapstructure:"cell_timeout" yaml:"cell_timeout"`
	ExecutionTimeout      time.Duration `mapstructure:"execution_timeout" yaml:"execution_timeout"`
	InlineOutputBytes     int           `mapstructure:"inline_output_bytes" yaml:"inline_output_bytes"`
	FileReadBytes         int           `mapstructure:"file_read_bytes" yaml:"file_read_bytes"`
}

type IntegrationsConfig struct {
	MLflow MLflowConfig `mapstructure:"mlflow" yaml:"mlflow"`
}

type MLflowConfig struct {
	Enabled               bool          `mapstructure:"enabled" yaml:"enabled"`
	DispatcherConcurrency int           `mapstructure:"dispatcher_concurrency" yaml:"dispatcher_concurrency"`
	BatchSize             int           `mapstructure:"batch_size" yaml:"batch_size"`
	RequestTimeout        time.Duration `mapstructure:"request_timeout" yaml:"request_timeout"`
	MaxAttemptsBeforeDead int           `mapstructure:"max_attempts_before_dead" yaml:"max_attempts_before_dead"`
	LeaseDuration         time.Duration `mapstructure:"lease_duration" yaml:"lease_duration"`
	PollInterval          time.Duration `mapstructure:"poll_interval" yaml:"poll_interval"`
}

type MCPConfig struct {
	AllowedOrigins []string      `mapstructure:"allowed_origins" yaml:"allowed_origins"`
	AllowedHosts   []string      `mapstructure:"allowed_hosts" yaml:"allowed_hosts"`
	SessionTTL     time.Duration `mapstructure:"session_ttl" yaml:"session_ttl"`
}

// DeploymentConfig selects how this installation participates in the
// Home/Member topology (docs/design/federation.md). Mode "" behaves exactly like "home"
// — today's default: full UI, plus an optional in-process runtime
// (runtime.type) acting as that Home's own Local Member.
type DeploymentConfig struct {
	Mode string `mapstructure:"mode" yaml:"mode"` // "" | "home" | "member"
	// MemberID is this installation's stable identity when mode is
	// "member". Auto-generated from hostname when empty.
	MemberID string `mapstructure:"member_id" yaml:"member_id"`
}

// HomeConfig describes the federation edge. Member mode uses ID, URL,
// EnrollmentToken and CAFile to dial Home. Home mode uses ID, TunnelAddr,
// Members and AllowInsecureTunnel to accept Members. The tunnel serves TLS
// (server.tls, or a certificate the Home generates in server.data_dir)
// unless AllowInsecureTunnel; see docs/design/federation.md#trust-model. A project's owner is chosen when it is created
// (POST /projects owner_member_id) and never changes.
type HomeConfig struct {
	ID              string            `mapstructure:"id" yaml:"id"`
	URL             string            `mapstructure:"url" yaml:"url"`
	EnrollmentToken string            `mapstructure:"enrollment_token" yaml:"enrollment_token"`
	CAFile          string            `mapstructure:"ca_file" yaml:"ca_file"`
	TunnelAddr      string            `mapstructure:"tunnel_addr" yaml:"tunnel_addr"`
	Members         map[string]string `mapstructure:"members" yaml:"members"`
	// AllowInsecureTunnel serves the tunnel listener in plaintext (h2c),
	// for a Home behind a TLS-terminating proxy or on a trusted network.
	AllowInsecureTunnel bool `mapstructure:"allow_insecure_tunnel" yaml:"allow_insecure_tunnel"`
}

// RuntimeConfig selects execution owned directly by the Piper server —
// required; there is no remote execution fallback. WorkloadAddr is the bind
// address of the execution plane's workload listener (/store, /metrics,
// /health), in home and member mode alike. WorkloadURL is the URL docker
// containers and k8s pods reach that listener's /store at (required for
// both). The Namespaces through PipelineRunner fields are k8s-only;
// Docker/Baremetal carry their own runtime-specific fields in their own
// sub-structs.
type RuntimeConfig struct {
	Type           string                  `mapstructure:"type" yaml:"type"`
	Namespaces     []string                `mapstructure:"namespaces" yaml:"namespaces"`
	Kubeconfig     string                  `mapstructure:"kubeconfig" yaml:"kubeconfig"`
	InCluster      bool                    `mapstructure:"in_cluster" yaml:"in_cluster"`
	WorkloadAddr   string                  `mapstructure:"workload_addr" yaml:"workload_addr"`
	WorkloadURL    string                  `mapstructure:"workload_url" yaml:"workload_url"`
	PipelineRunner K8sPipelineRunnerConfig `mapstructure:"pipeline_runner" yaml:"pipeline_runner"`
	// PodTemplate is the default of every k8s pod. It is read from the file
	// only, by yaml: viper lowercases the keys of a map.
	PodTemplate map[string]any          `mapstructure:"-" yaml:"pod_template,omitempty"`
	Docker      *RuntimeDockerConfig    `mapstructure:"docker" yaml:"docker,omitempty"`
	Baremetal   *RuntimeBaremetalConfig `mapstructure:"baremetal" yaml:"baremetal,omitempty"`
}

// RuntimeDockerConfig configures runtime.type: docker (direct, in-process
// Docker pipeline execution — no worker tunnel involved).
type RuntimeDockerConfig struct {
	Network     string `mapstructure:"network" yaml:"network"`
	Concurrency int    `mapstructure:"concurrency" yaml:"concurrency"`
}

// RuntimeBaremetalConfig configures runtime.type: baremetal (direct,
// in-process subprocess pipeline execution — no worker tunnel involved).
type RuntimeBaremetalConfig struct {
	MetaDir     string `mapstructure:"meta_dir" yaml:"meta_dir"`
	Concurrency int    `mapstructure:"concurrency" yaml:"concurrency"`
	// PreparedTTL keeps a directory made by a step with run.reuse_prepare this
	// long after its last use; 0 keeps it.
	PreparedTTL time.Duration `mapstructure:"prepared_ttl" yaml:"prepared_ttl"`
}

type LogConfig struct {
	Format string `mapstructure:"format" yaml:"format"`
	Level  string `mapstructure:"level" yaml:"level"`
}

type StorageConfig struct {
	URL   string `mapstructure:"url" yaml:"url"`
	Token string `mapstructure:"token" yaml:"token"`
}

type StatsConfig struct {
	Spool   StatsSpoolConfig   `mapstructure:"spool" yaml:"spool"`
	Metrics StatsBackendConfig `mapstructure:"metrics" yaml:"metrics"`
}

type StatsSpoolConfig struct {
	Dir      string `mapstructure:"dir" yaml:"dir"`
	MaxBytes int64  `mapstructure:"max_bytes" yaml:"max_bytes"`
}

type StatsBackendConfig struct {
	URL             string        `mapstructure:"url" yaml:"url"`
	Username        string        `mapstructure:"username" yaml:"username"`
	Password        string        `mapstructure:"password" yaml:"password"`
	Token           string        `mapstructure:"token" yaml:"token"`
	AutoCreate      bool          `mapstructure:"auto_create" yaml:"auto_create"`
	Retention       time.Duration `mapstructure:"retention" yaml:"retention"`
	ManageRetention bool          `mapstructure:"manage_retention" yaml:"manage_retention"`
}

// ServerConfig: HTTPAddr is the control listener (UI and /api). It has no
// loader default so member mode, which serves no control listener, can
// reject it; home mode falls back to DefaultHTTPAddr.
type ServerConfig struct {
	HTTPAddr                 string          `mapstructure:"http_addr" yaml:"http_addr"`
	WorkloadKey              string          `mapstructure:"workload_key" yaml:"workload_key"`
	MetricsToken             string          `mapstructure:"metrics_token" yaml:"metrics_token"`
	AuthSigningKey           string          `mapstructure:"auth_signing_key" yaml:"auth_signing_key"`
	AllowInsecureTrustedMode bool            `mapstructure:"allow_insecure_trusted_mode" yaml:"allow_insecure_trusted_mode"`
	DisableSignUp            bool            `mapstructure:"disable_sign_up" yaml:"disable_sign_up"`
	SecretEncryptionKey      string          `mapstructure:"secret_encryption_key" yaml:"secret_encryption_key"`
	AllowInsecureDevKey      bool            `mapstructure:"allow_insecure_dev_key" yaml:"allow_insecure_dev_key"`
	TLS                      TLSConfig       `mapstructure:"tls" yaml:"tls"`
	DB                       DBConfig        `mapstructure:"db" yaml:"db"`
	DataDir                  string          `mapstructure:"data_dir" yaml:"data_dir"`
	Retention                RetentionConfig `mapstructure:"retention" yaml:"retention"`
	Schedule                 ScheduleConfig  `mapstructure:"schedule" yaml:"schedule"`
}

type TLSConfig struct {
	Enabled  bool   `mapstructure:"enabled" yaml:"enabled"`
	CertFile string `mapstructure:"cert_file" yaml:"cert_file"`
	KeyFile  string `mapstructure:"key_file" yaml:"key_file"`
}

// DBConfig holds one database block per plane
// (docs/design/control-execution-split.md §2). Each plane opens only its own
// database. Member mode runs only the execution plane and rejects Control.
type DBConfig struct {
	Control   DatabaseConfig `mapstructure:"control" yaml:"control"`
	Execution DatabaseConfig `mapstructure:"execution" yaml:"execution"`
}

// DatabaseConfig selects one plane's database. Driver is sqlite (the
// default) or postgres. Path is the SQLite file (default control.db or
// execution.db under server.data_dir); DSN is the Postgres connection string.
// The two planes' DSNs may name the same Postgres database.
type DatabaseConfig struct {
	Driver string `mapstructure:"driver" yaml:"driver"`
	DSN    string `mapstructure:"dsn" yaml:"dsn"`
	Path   string `mapstructure:"path" yaml:"path"`
}

type RetentionConfig struct {
	RunTTL      time.Duration `mapstructure:"run_ttl" yaml:"run_ttl"`
	ArtifactTTL time.Duration `mapstructure:"artifact_ttl" yaml:"artifact_ttl"`
	RecordTTL   time.Duration `mapstructure:"record_ttl" yaml:"record_ttl"`
	AuditTTL    time.Duration `mapstructure:"audit_ttl" yaml:"audit_ttl"`
}

type ScheduleConfig struct {
	MisfirePolicy      string        `mapstructure:"misfire_policy" yaml:"misfire_policy"`
	MisfireGracePeriod time.Duration `mapstructure:"misfire_grace_period" yaml:"misfire_grace_period"`
}

type K8sPipelineRunnerConfig struct {
	Image           string `mapstructure:"image" yaml:"image"`
	ImagePullPolicy string `mapstructure:"image_pull_policy" yaml:"image_pull_policy"`
}
