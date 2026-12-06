package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/loykin/piper/pkg/integration/mlflow"
	"github.com/loykin/piper/pkg/notebook/execution"
	"github.com/loykin/piper/pkg/statsstore"
)

const (
	InfrastructureBaremetal = "baremetal"
	InfrastructureDocker    = "docker"
	InfrastructureK8s       = "k8s"
)

const (
	DeploymentModeHome   = "home"
	DeploymentModeMember = "member"
)

func ValidateServer(c RootConfig) error {
	if c.Stats.Spool.MaxBytes < 0 {
		return fmt.Errorf("config: stats.spool.max_bytes must not be negative")
	}
	if c.Stats.Logs.Retention < 0 {
		return fmt.Errorf("config: stats.logs.retention must not be negative")
	}
	if c.Stats.Metrics.Retention < 0 {
		return fmt.Errorf("config: stats.metrics.retention must not be negative")
	}
	if err := statsstore.ValidateBackendURL("logs", c.Stats.Logs.URL); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := statsstore.ValidateBackendURL("metrics", c.Stats.Metrics.URL); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if c.Server.TLS.Enabled && (c.Server.TLS.CertFile == "" || c.Server.TLS.KeyFile == "") {
		return fmt.Errorf("config: server.tls requires cert_file and key_file")
	}
	if err := validateDatabase("server.db.control", c.Server.DB.Control); err != nil {
		return err
	}
	if err := validateDatabase("server.db.execution", c.Server.DB.Execution); err != nil {
		return err
	}
	if err := validateRuntime(c); err != nil {
		return err
	}
	if err := validateDeployment(c); err != nil {
		return err
	}
	if err := validateNotebookPortRange(c); err != nil {
		return err
	}
	if err := validateNotebookExecution(c.NotebookExecution); err != nil {
		return err
	}
	if err := validateIntegrations(c.Integrations); err != nil {
		return err
	}
	if c.MCP.Enabled && len(c.MCP.AllowedOrigins) == 0 {
		return fmt.Errorf("config: mcp.allowed_origins must not be empty when mcp.enabled is true")
	}
	if c.MCP.SessionTTL < 0 {
		return fmt.Errorf("config: mcp.session_ttl must not be negative")
	}
	return nil
}

// validateDatabase checks one plane's database block.
func validateDatabase(key string, db DatabaseConfig) error {
	switch db.Driver {
	case "", "sqlite":
		if db.DSN != "" {
			return fmt.Errorf("config: %s.dsn is only valid with driver postgres", key)
		}
	case "postgres":
		if db.DSN == "" {
			return fmt.Errorf("config: %s.dsn is required for postgres", key)
		}
		if db.Path != "" {
			return fmt.Errorf("config: %s.path is only valid with driver sqlite", key)
		}
	default:
		return fmt.Errorf("config: %s.driver must be sqlite or postgres", key)
	}
	return nil
}

// validateNotebookExecution and validateIntegrations delegate to the
// execution/mlflow packages' own ValidateConfig/ValidateDispatcherConfig so
// this CLI/viper config layer and piper.Config's runtime Validate() (which
// a library caller can reach directly, bypassing this loader entirely)
// reject the exact same configs — see those functions' doc comments.
func validateNotebookExecution(c NotebookExecutionConfig) error {
	if err := execution.ValidateConfig(
		c.MCPPolicy,
		c.MaxRunningPerNotebook, c.MaxKernelsPerNotebook, c.MaxQueuedPerProject,
		c.KernelIdleTTL, c.CellTimeout, c.ExecutionTimeout,
		c.InlineOutputBytes, c.FileReadBytes,
	); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

func validateIntegrations(c IntegrationsConfig) error {
	m := c.MLflow
	if err := mlflow.ValidateDispatcherConfig(
		m.DispatcherConcurrency, m.BatchSize, m.MaxAttemptsBeforeDead,
		m.RequestTimeout, m.LeaseDuration, m.PollInterval,
		m.AllowedHosts, m.AllowedCIDRs,
	); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

// validateDeployment validates deployment.mode (docs/design/federation.md). runtime.type
// is validated unconditionally by validateRuntime (called before this), so
// member mode's runtime requirement doesn't need to be re-checked here.
func validateDeployment(c RootConfig) error {
	switch c.Deployment.Mode {
	case "", DeploymentModeHome:
		return validateHomeFederation(c)
	case DeploymentModeMember:
		// A Member serves no control listener; its only listener is the
		// workload listener at runtime.workload_addr.
		if c.Server.HTTPAddr != "" {
			return fmt.Errorf("config: server.http_addr is not used when deployment.mode is member; set runtime.workload_addr for the workload listener")
		}
		// A Member runs only the execution plane and opens only its database.
		if c.Server.DB.Control != (DatabaseConfig{}) {
			return fmt.Errorf("config: server.db.control is not used when deployment.mode is member; a Member opens only server.db.execution")
		}
		if c.Home.ID == "" {
			return fmt.Errorf("config: home.id is required when deployment.mode is member")
		}
		if c.Home.URL == "" {
			return fmt.Errorf("config: home.url is required when deployment.mode is member")
		}
		homeURL, err := url.Parse(c.Home.URL)
		if err != nil || homeURL.Host == "" || (homeURL.Scheme != "http" && homeURL.Scheme != "https") {
			return fmt.Errorf("config: home.url must be an http or https URL when deployment.mode is member")
		}
		if c.Home.EnrollmentToken == "" {
			return fmt.Errorf("config: home.enrollment_token is required when deployment.mode is member")
		}
		return nil
	default:
		return fmt.Errorf("config: deployment.mode must be home, member, or empty")
	}
}

func validateHomeFederation(c RootConfig) error {
	if WorkloadAddr(c) == HTTPAddr(c) {
		return fmt.Errorf("config: runtime.workload_addr must differ from server.http_addr (%s)", HTTPAddr(c))
	}
	if c.Home.TunnelAddr == "" {
		if len(c.Home.Members) != 0 {
			return fmt.Errorf("config: home.tunnel_addr is required when home.members is configured")
		}
		return nil
	}
	if c.Home.ID == "" {
		return fmt.Errorf("config: home.id is required when home.tunnel_addr is configured")
	}
	if len(c.Home.Members) == 0 {
		return fmt.Errorf("config: home.members must contain at least one member when home.tunnel_addr is configured")
	}
	for memberID, token := range c.Home.Members {
		if strings.TrimSpace(memberID) == "" || strings.TrimSpace(token) == "" {
			return fmt.Errorf("config: home.members must contain non-empty member IDs and tokens")
		}
	}
	return nil
}

// WorkloadAddr is the workload listener's effective address.
func WorkloadAddr(c RootConfig) string {
	if c.Runtime.WorkloadAddr == "" {
		return DefaultWorkloadAddr
	}
	return c.Runtime.WorkloadAddr
}

// validateNotebookPortRange checks notebook.port_range on the runtimes that
// publish notebooks on host ports (docker, baremetal). The range must not
// contain a port this server listens on: a notebook published there would
// shadow that listener (for example, containers dialling runtime.workload_url
// would reach Jupyter instead of /store).
func validateNotebookPortRange(c RootConfig) error {
	if c.Runtime.Type != InfrastructureDocker && c.Runtime.Type != InfrastructureBaremetal {
		return nil
	}
	if c.Notebook.PortRange == "" {
		return nil
	}
	lo, hi, ok := strings.Cut(c.Notebook.PortRange, "-")
	start, err1 := strconv.Atoi(strings.TrimSpace(lo))
	end, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if !ok || err1 != nil || err2 != nil || start <= 0 || end < start || end > 65535 {
		return fmt.Errorf("config: notebook.port_range must be START-END with 0 < START <= END <= 65535, got %q", c.Notebook.PortRange)
	}
	listeners := []struct{ key, addr string }{{"runtime.workload_addr", WorkloadAddr(c)}}
	if c.Deployment.Mode != DeploymentModeMember {
		listeners = append(listeners, struct{ key, addr string }{"server.http_addr", HTTPAddr(c)})
	}
	for _, l := range listeners {
		_, portText, err := net.SplitHostPort(l.addr)
		if err != nil {
			return fmt.Errorf("config: %s %q: %w", l.key, l.addr, err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return fmt.Errorf("config: %s %q: invalid port", l.key, l.addr)
		}
		if port >= start && port <= end {
			return fmt.Errorf("config: notebook.port_range %s contains the %s port %d; notebooks published there would shadow that listener", c.Notebook.PortRange, l.key, port)
		}
	}
	return nil
}

// HTTPAddr is the control listener's effective address in home mode.
func HTTPAddr(c RootConfig) string {
	if c.Server.HTTPAddr == "" {
		return DefaultHTTPAddr
	}
	return c.Server.HTTPAddr
}

// validateRuntime validates runtime.type — required; there is no
// remote-worker fallback for an empty value.
func validateRuntime(c RootConfig) error {
	switch c.Runtime.Type {
	case "":
		return fmt.Errorf("config: runtime.type is required (k8s, docker, or baremetal)")
	case InfrastructureK8s:
		return validateK8sDirectRuntime(c)
	case InfrastructureDocker:
		return validateDockerDirectRuntime(c)
	case InfrastructureBaremetal:
		return validateBaremetalDirectRuntime(c)
	default:
		return fmt.Errorf("config: runtime.type must be k8s, docker, or baremetal")
	}
}

func validateK8sDirectRuntime(c RootConfig) error {
	if c.Runtime.InCluster && c.Runtime.Kubeconfig != "" {
		return fmt.Errorf("config: runtime.in_cluster and runtime.kubeconfig are mutually exclusive")
	}
	if !c.Runtime.InCluster && c.Runtime.Kubeconfig == "" {
		return fmt.Errorf("config: runtime.kubeconfig is required outside the cluster")
	}
	if len(c.Runtime.Namespaces) == 0 {
		return fmt.Errorf("config: runtime.namespaces must contain at least one allowed namespace")
	}
	if err := unique("runtime.namespaces", c.Runtime.Namespaces); err != nil {
		return err
	}
	switch c.Runtime.PipelineRunner.ImagePullPolicy {
	case "", "Always", "IfNotPresent", "Never":
	default:
		return fmt.Errorf("config: runtime.pipeline_runner.image_pull_policy must be Always, IfNotPresent, or Never")
	}
	return nil
}

// validateDockerDirectRuntime validates runtime.type: docker (direct,
// in-process Docker pipeline execution). runtime.workload_url is checked by
// app.Config.Validate, as for k8s.
func validateDockerDirectRuntime(c RootConfig) error {
	var docker RuntimeDockerConfig
	if c.Runtime.Docker != nil {
		docker = *c.Runtime.Docker
	}
	if docker.Concurrency < 0 {
		return fmt.Errorf("config: runtime.docker.concurrency must not be negative")
	}
	return nil
}

// validateBaremetalDirectRuntime validates runtime.type: baremetal (direct,
// in-process subprocess pipeline execution). Baremetal steps use the
// server's own store, so runtime.workload_url does not apply.
func validateBaremetalDirectRuntime(c RootConfig) error {
	var baremetal RuntimeBaremetalConfig
	if c.Runtime.Baremetal != nil {
		baremetal = *c.Runtime.Baremetal
	}
	if baremetal.Concurrency < 0 {
		return fmt.Errorf("config: runtime.baremetal.concurrency must not be negative")
	}
	return nil
}

func unique(key string, values []string) error {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] {
			return fmt.Errorf("config: %s contains duplicate %q", key, v)
		}
		seen[v] = true
	}
	return nil
}
