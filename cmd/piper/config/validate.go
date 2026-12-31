package config

import (
	"fmt"
	"net"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/statsstore"
)

// Runtime names, as in runtime.type (owned by internal/manifest).
const (
	RuntimeBaremetal = manifest.RuntimeBaremetal
	RuntimeDocker    = manifest.RuntimeDocker
	RuntimeK8s       = manifest.RuntimeK8s
)

const (
	DeploymentModeHome   = "home"
	DeploymentModeMember = "member"
)

func ValidateServer(c RootConfig) error {
	if c.Stats.Spool.MaxBytes < 0 {
		return fmt.Errorf("config: stats.spool.max_bytes must not be negative")
	}
	if c.Stats.Metrics.Retention < 0 {
		return fmt.Errorf("config: stats.metrics.retention must not be negative")
	}
	for key, ttl := range map[string]time.Duration{"run_ttl": c.Server.Retention.RunTTL, "artifact_ttl": c.Server.Retention.ArtifactTTL,
		"record_ttl": c.Server.Retention.RecordTTL, "audit_ttl": c.Server.Retention.AuditTTL} {
		if ttl < 0 {
			return fmt.Errorf("config: server.retention.%s must not be negative", key)
		}
	}
	if err := statsstore.ValidateBackendURL(c.Stats.Metrics.URL); err != nil {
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
	if err := c.Outbound.Validate(); err != nil {
		return fmt.Errorf("config: %w", err)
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
		c.MaxRunningPerNotebook, c.MaxQueuedPerProject,
		c.CellTimeout, c.ExecutionTimeout,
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
	); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

// ExecutionPlaneKeys are the keys only an execution plane reads. A
// control-plane-only Home (home mode, empty runtime.type) rejects them
// instead of ignoring them (docs/design/control-execution-split.md §4).
var ExecutionPlaneKeys = []string{
	"runtime", "storage", "stats", "notebook", "notebook_execution", "integrations", "outbound",
	"mcp.session_ttl",
	"server.workload_key", "server.secret_encryption_key", "server.allow_insecure_dev_key",
	"server.retention.run_ttl", "server.retention.artifact_ttl", "server.retention.record_ttl",
	"server.schedule", "server.db.execution",
}

// ControlPlaneKeys are the keys only a control plane reads. A Member
// (execution plane only) rejects them.
var ControlPlaneKeys = []string{
	"server.http_addr", "server.auth_signing_key", "server.allow_insecure_trusted_mode", "server.disable_sign_up",
	"server.retention.audit_ttl",
	"server.db.control", "home.tunnel_addr", "home.members", "home.allow_insecure_tunnel",
	"mcp.allowed_origins", "mcp.allowed_hosts",
}

// configuredKeys returns the keys among keys whose value differs from the
// loader default (Defaults): a key equal to its default configures nothing.
// A key names a field or a block (all of its fields) by its YAML path.
func configuredKeys(c RootConfig, keys []string) []string {
	defaults := reflect.ValueOf(Defaults())
	value := reflect.ValueOf(c)
	var out []string
	for _, key := range keys {
		if !sameConfigValue(fieldAt(value, key), fieldAt(defaults, key)) {
			out = append(out, key)
		}
	}
	return out
}

// fieldAt returns the field of v at the dotted mapstructure path key.
func fieldAt(v reflect.Value, key string) reflect.Value {
	for _, name := range strings.Split(key, ".") {
		v = derefConfig(v)
		t := v.Type()
		found := false
		for i := 0; i < t.NumField(); i++ {
			if strings.Split(t.Field(i).Tag.Get("mapstructure"), ",")[0] == name {
				v, found = v.Field(i), true
				break
			}
		}
		if !found {
			panic("config: unknown key " + key)
		}
	}
	return v
}

// sameConfigValue is reflect.DeepEqual except that a nil pointer block
// equals a pointer to its zero value. The loader registers defaults for
// the fields of every pointer block (runtime.docker, runtime.baremetal), so
// a file that leaves such a block out decodes it as a pointer to zero,
// while Defaults() leaves it nil; both configure nothing.
func sameConfigValue(a, b reflect.Value) bool {
	a, b = derefConfig(a), derefConfig(b)
	if a.Kind() != reflect.Struct {
		return reflect.DeepEqual(a.Interface(), b.Interface())
	}
	for i := 0; i < a.NumField(); i++ {
		if !sameConfigValue(a.Field(i), b.Field(i)) {
			return false
		}
	}
	return true
}

// derefConfig follows pointers, reading a nil one as its type's zero value.
func derefConfig(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Zero(v.Type().Elem())
		}
		v = v.Elem()
	}
	return v
}

// validateDeployment validates deployment.mode (docs/design/federation.md)
// and which plane's keys each mode accepts.
func validateDeployment(c RootConfig) error {
	switch c.Deployment.Mode {
	case "", DeploymentModeHome:
		if c.Runtime.Type == "" {
			if err := validateControlPlaneOnlyHome(c); err != nil {
				return err
			}
		}
		return validateHomeFederation(c)
	case DeploymentModeMember:
		if c.Runtime.Type == "" {
			return fmt.Errorf("config: runtime.type is required when deployment.mode is member (k8s, docker, or baremetal)")
		}
		// A Member runs only the execution plane: no control listener (its
		// only listener is the workload listener at runtime.workload_addr),
		// no user auth, no control database, no tunnel server and no MCP
		// edge check.
		if keys := configuredKeys(c, ControlPlaneKeys); len(keys) > 0 {
			return fmt.Errorf("config: %s is a control-plane key and is not used when deployment.mode is member", strings.Join(keys, ", "))
		}
		if c.Home.ID == "" {
			return fmt.Errorf("config: home.id is required when deployment.mode is member")
		}
		if c.Home.URL == "" {
			return fmt.Errorf("config: home.url is required when deployment.mode is member")
		}
		// The Member follows home.url's scheme: https (the default Home
		// tunnel), or http for a Home with home.allow_insecure_tunnel. A
		// scheme that does not match the Home fails at connect
		// (docs/design/federation.md#trust-model).
		homeURL, err := url.Parse(c.Home.URL)
		if err != nil || homeURL.Host == "" || (homeURL.Scheme != "https" && homeURL.Scheme != "http") {
			return fmt.Errorf("config: home.url must be an https or http URL when deployment.mode is member")
		}
		if homeURL.Scheme == "http" && c.Home.CAFile != "" {
			return fmt.Errorf("config: home.ca_file needs an https home.url")
		}
		if c.Home.EnrollmentToken == "" {
			return fmt.Errorf("config: home.enrollment_token is required when deployment.mode is member")
		}
		return nil
	default:
		return fmt.Errorf("config: deployment.mode must be home, member, or empty")
	}
}

// validateControlPlaneOnlyHome checks a Home without a runtime: it has no
// Local Member, so every project belongs to a remote Member, and the
// execution-plane keys would be silently ignored.
func validateControlPlaneOnlyHome(c RootConfig) error {
	if c.Home.TunnelAddr == "" || len(c.Home.Members) == 0 {
		return fmt.Errorf("config: a Home without a runtime needs at least one Member: set home.tunnel_addr and home.members, or set runtime.type")
	}
	if keys := configuredKeys(c, ExecutionPlaneKeys); len(keys) > 0 {
		return fmt.Errorf("config: %s is an execution-plane key and is not used by a Home without a runtime (runtime.type is empty)", strings.Join(keys, ", "))
	}
	return nil
}

func validateHomeFederation(c RootConfig) error {
	if c.Runtime.Type != "" && WorkloadAddr(c) == HTTPAddr(c) {
		return fmt.Errorf("config: runtime.workload_addr must differ from server.http_addr (%s)", HTTPAddr(c))
	}
	if c.Home.TunnelAddr == "" {
		if len(c.Home.Members) != 0 {
			return fmt.Errorf("config: home.tunnel_addr is required when home.members is configured")
		}
		if c.Home.AllowInsecureTunnel {
			return fmt.Errorf("config: home.allow_insecure_tunnel needs home.tunnel_addr")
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
	if c.Runtime.Type != RuntimeDocker && c.Runtime.Type != RuntimeBaremetal {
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

// validateRuntime validates runtime.type. Empty means no execution plane:
// valid only for a control-plane-only Home (validateDeployment).
func validateRuntime(c RootConfig) error {
	if len(c.Runtime.PodTemplate) > 0 && c.Runtime.Type != RuntimeK8s {
		return fmt.Errorf("config: runtime.pod_template needs runtime.type k8s")
	}
	switch c.Runtime.Type {
	case "":
		return nil
	case RuntimeK8s:
		return validateK8sDirectRuntime(c)
	case RuntimeDocker:
		return validateDockerDirectRuntime(c)
	case RuntimeBaremetal:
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
	if _, err := manifest.ParseDefaultPodTemplate(c.Runtime.PodTemplate); err != nil {
		return fmt.Errorf("config: runtime.pod_template: %w", err)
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
	if baremetal.PreparedTTL < 0 {
		return fmt.Errorf("config: runtime.baremetal.prepared_ttl must not be negative")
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
