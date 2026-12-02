package piper

import (
	"github.com/loykin/piper/internal/app"
	storemod "github.com/loykin/piper/internal/store"
)

// The configuration and option types are defined next to the server
// composition in internal/app, which needs them; these aliases are their
// public names. Field documentation is on the aliased types.

// Runtime types for RuntimeConfig.Type.
const (
	RuntimeK8s       = app.RuntimeK8s
	RuntimeDocker    = app.RuntimeDocker
	RuntimeBaremetal = app.RuntimeBaremetal
)

type (
	Config                   = app.Config
	AuthConfig               = app.AuthConfig
	AuthDependencies         = app.AuthDependencies
	AuthFactory              = app.AuthFactory
	LoginRouteProvider       = app.LoginRouteProvider
	Hooks                    = app.Hooks
	RunFilter                = app.RunFilter
	GitConfig                = app.GitConfig
	StorageConfig            = app.StorageConfig
	StatsConfig              = app.StatsConfig
	StatsSpoolConfig         = app.StatsSpoolConfig
	StatsBackendConfig       = app.StatsBackendConfig
	ServerConfig             = app.ServerConfig
	TLSConfig                = app.TLSConfig
	RetentionConfig          = app.RetentionConfig
	QueueConfig              = app.QueueConfig
	ScheduleConfig           = app.ScheduleConfig
	ServingConfig            = app.ServingConfig
	NotebookRuntimeConfig    = app.NotebookRuntimeConfig
	NotebookExecutionConfig  = app.NotebookExecutionConfig
	RuntimeConfig            = app.RuntimeConfig
	K8sRuntimeConfig         = app.K8sRuntimeConfig
	DockerRuntimeConfig      = app.DockerRuntimeConfig
	BaremetalRuntimeConfig   = app.BaremetalRuntimeConfig
	IntegrationsConfig       = app.IntegrationsConfig
	MlflowIntegrationsConfig = app.MlflowIntegrationsConfig
	MCPConfig                = app.MCPConfig
	ExternalReposConfig      = storemod.ExternalReposConfig

	ServeOption           = app.ServeOption
	RunOptions            = app.RunOptions
	BuiltinVars           = app.BuiltinVars
	SystemSettings        = app.SystemSettings
	RuntimeSettings       = app.RuntimeSettings
	ArtifactStoreSettings = app.ArtifactStoreSettings
	StorageSettingsView   = app.StorageSettingsView
	StorageTestResult     = app.StorageTestResult
	StorageObjectInfo     = app.StorageObjectInfo
)

// DefaultConfig returns the configuration New fills empty fields from.
func DefaultConfig() Config { return app.DefaultConfig() }
