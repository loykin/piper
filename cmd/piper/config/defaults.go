package config

import "time"

// DefaultHTTPAddr is the control listener's address in home mode when
// server.http_addr is unset. DefaultWorkloadAddr is runtime.workload_addr's
// default in every mode.
const (
	DefaultHTTPAddr     = ":8080"
	DefaultWorkloadAddr = ":8081"
)

func Defaults() RootConfig {
	return RootConfig{
		Version: 4,
		Log:     LogConfig{Format: "text", Level: "info"},
		Stats: StatsConfig{
			Spool:   StatsSpoolConfig{MaxBytes: 1 << 30},
			Metrics: StatsBackendConfig{AutoCreate: true, ManageRetention: true},
		},
		Runtime: RuntimeConfig{
			WorkloadAddr: DefaultWorkloadAddr,
			Baremetal:    &RuntimeBaremetalConfig{PreparedTTL: 7 * 24 * time.Hour},
		},
		Server: ServerConfig{
			DataDir:   "./piper-outputs",
			Retention: RetentionConfig{RecordTTL: 90 * 24 * time.Hour, AuditTTL: 365 * 24 * time.Hour},
			Schedule:  ScheduleConfig{MisfirePolicy: "run_once", MisfireGracePeriod: 5 * time.Minute},
		},
		Notebook: NotebookConfig{NotebooksRoot: "./notebooks", PortRange: "8888-9900"},
		NotebookExecution: NotebookExecutionConfig{
			MCPPolicy: "approval_required", MaxRunningPerNotebook: 1,
			MaxQueuedPerProject: 20,
			CellTimeout:         5 * time.Minute,
			ExecutionTimeout:    time.Hour, InlineOutputBytes: 65536, FileReadBytes: 1048576,
		},
		Integrations: IntegrationsConfig{MLflow: MLflowConfig{
			DispatcherConcurrency: 2, BatchSize: 100, RequestTimeout: 10 * time.Second,
			MaxAttemptsBeforeDead: 20, LeaseDuration: 30 * time.Second, PollInterval: 5 * time.Second,
		}},
		MCP: MCPConfig{SessionTTL: 30 * time.Minute},
	}
}
