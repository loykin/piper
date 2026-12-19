package piper

import (
	"github.com/loykin/piper/internal/app"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/outbound"
	"github.com/loykin/piper/internal/store"
)

// The configuration and option types are defined next to their owner: the
// process-wide Config in internal/app (the bundling root), the auth types in
// internal/controlplane, the runtime, storage and workload types in
// internal/execplane and the outbound URL policy in internal/outbound. These aliases are their public names. Field
// documentation is on the aliased types.

// Runtime types for RuntimeConfig.Type.
const (
	RuntimeK8s       = app.RuntimeK8s
	RuntimeDocker    = app.RuntimeDocker
	RuntimeBaremetal = app.RuntimeBaremetal
)

type (
	Config             = app.Config
	DBConfig           = app.DBConfig
	ServerConfig       = app.ServerConfig
	MCPConfig          = app.MCPConfig
	ServeOption        = app.ServeOption
	TLSConfig          = httpx.TLSConfig
	MemberTunnelConfig = membertunnel.Config

	AuthConfig         = controlplane.AuthConfig
	AuthDependencies   = controlplane.AuthDependencies
	AuthFactory        = controlplane.AuthFactory
	LoginRouteProvider = controlplane.LoginRouteProvider
	DatabaseConfig     = store.DBConfig

	Hooks                    = execplane.Hooks
	RunFilter                = execplane.RunFilter
	StorageConfig            = execplane.StorageConfig
	StatsConfig              = execplane.StatsConfig
	StatsSpoolConfig         = execplane.StatsSpoolConfig
	StatsBackendConfig       = execplane.StatsBackendConfig
	RetentionConfig          = execplane.RetentionConfig
	QueueConfig              = execplane.QueueConfig
	ScheduleConfig           = execplane.ScheduleConfig
	NotebookRuntimeConfig    = execplane.NotebookRuntimeConfig
	NotebookExecutionConfig  = execplane.NotebookExecutionConfig
	RuntimeConfig            = execplane.RuntimeConfig
	K8sRuntimeConfig         = execplane.K8sRuntimeConfig
	DockerRuntimeConfig      = execplane.DockerRuntimeConfig
	BaremetalRuntimeConfig   = execplane.BaremetalRuntimeConfig
	IntegrationsConfig       = execplane.IntegrationsConfig
	MlflowIntegrationsConfig = execplane.MlflowIntegrationsConfig
	OutboundPolicy           = outbound.Policy

	RunOptions            = execplane.RunOptions
	BuiltinVars           = execplane.BuiltinVars
	SystemSettings        = execplane.SystemSettings
	RuntimeSettings       = execplane.RuntimeSettings
	ArtifactStoreSettings = execplane.ArtifactStoreSettings
	StorageSettingsView   = execplane.StorageSettingsView
	StorageTestRequest    = execplane.StorageTestRequest
	StorageTestResult     = execplane.StorageTestResult
)

// DefaultConfig returns the configuration New fills empty fields from.
func DefaultConfig() Config { return app.DefaultConfig() }
