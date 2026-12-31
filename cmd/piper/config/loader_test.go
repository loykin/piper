package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
)

func TestLoaderDecodesStatsRetention(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\nstats:\n  spool:\n    max_bytes: 4096\n  metrics:\n    retention: 90m\n"))
	cfg, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Stats.Spool.MaxBytes != 4096 || cfg.Stats.Metrics.Retention != 90*time.Minute {
		t.Fatalf("unexpected stats config: %#v", cfg.Stats)
	}
}

func TestLoaderPreparedTTL(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"":                        7 * 24 * time.Hour,
		"    concurrency: 2\n":    7 * 24 * time.Hour,
		"    prepared_ttl: 0s\n":  0,
		"    prepared_ttl: 48h\n": 48 * time.Hour,
	} {
		l := NewLoader()
		l.SetConfigFile(writeConfig(t, "version: 4\nruntime:\n  type: baremetal\n  baremetal:\n"+text))
		cfg, err := l.Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Runtime.Baremetal == nil || cfg.Runtime.Baremetal.PreparedTTL != want {
			t.Errorf("%q = %+v", text, cfg.Runtime.Baremetal)
		}
	}
}

func TestLoaderDecodesNotebookExecutionMLflowAndMCP(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, `version: 4
notebook_execution:
  mcp_policy: allowed
  max_running_per_notebook: 3
  execution_timeout: 2h
integrations:
  mlflow:
    enabled: true
    batch_size: 25
outbound:
  allow_http: true
  trusted_hosts: [mlflow.example.com]
  trusted_cidrs: [10.0.0.0/8]
mcp:
  allowed_origins: [https://app.example.com]
  session_ttl: 45m
`))
	cfg, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NotebookExecution.MCPPolicy != "allowed" || cfg.NotebookExecution.MaxRunningPerNotebook != 3 || cfg.NotebookExecution.ExecutionTimeout != 2*time.Hour {
		t.Fatalf("unexpected notebook execution config: %#v", cfg.NotebookExecution)
	}
	if !cfg.Integrations.MLflow.Enabled || cfg.Integrations.MLflow.BatchSize != 25 {
		t.Fatalf("unexpected MLflow config: %#v", cfg.Integrations.MLflow)
	}
	if !cfg.Outbound.AllowHTTP || len(cfg.Outbound.TrustedHosts) != 1 || len(cfg.Outbound.TrustedCIDRs) != 1 {
		t.Fatalf("unexpected outbound config: %#v", cfg.Outbound)
	}
	if cfg.MCP.SessionTTL != 45*time.Minute || len(cfg.MCP.AllowedOrigins) != 1 {
		t.Fatalf("unexpected MCP config: %#v", cfg.MCP)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "piper.yaml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoaderCachesDecodedConfig(t *testing.T) {
	t.Setenv("PIPER_LOG_FORMAT", "json")
	l := NewLoader()
	first, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIPER_LOG_FORMAT", "text")
	second, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if first.Log.Format != "json" || second.Log.Format != "json" {
		t.Fatalf("cache mismatch: %q %q", first.Log.Format, second.Log.Format)
	}
}

func TestLoaderUsesProjectRelativeDefaultConfig(t *testing.T) {
	projectDir := t.TempDir()
	t.Chdir(projectDir)
	configPath := filepath.Join(projectDir, DefaultConfigPath())
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("version: 4\nserver:\n  http_addr: ':4321'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := NewLoader().Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.HTTPAddr != ":4321" {
		t.Fatalf("http_addr = %q, want :4321", cfg.Server.HTTPAddr)
	}
}

func TestLoaderDoesNotReadHomeConfig(t *testing.T) {
	projectDir := t.TempDir()
	homeDir := t.TempDir()
	t.Chdir(projectDir)
	t.Setenv("HOME", homeDir)
	if err := os.WriteFile(filepath.Join(homeDir, ".piper.yaml"), []byte("version: 4\nserver:\n  http_addr: ':9999'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := NewLoader().Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.HTTPAddr != "" {
		t.Fatalf("home config leaked into project: http_addr = %q", cfg.Server.HTTPAddr)
	}
}

// server.http_addr has no loader default (member mode rejects it; home mode
// falls back to DefaultHTTPAddr); runtime.workload_addr defaults to :8081.
func TestLoaderListenerDefaults(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\n"))
	cfg, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.HTTPAddr != "" || HTTPAddr(cfg) != DefaultHTTPAddr {
		t.Fatalf("http_addr = %q (effective %q), want unset (effective %q)", cfg.Server.HTTPAddr, HTTPAddr(cfg), DefaultHTTPAddr)
	}
	if cfg.Runtime.WorkloadAddr != ":8081" {
		t.Fatalf("runtime.workload_addr = %q, want :8081", cfg.Runtime.WorkloadAddr)
	}
}

func TestLoaderReportsWinningSources(t *testing.T) {
	t.Setenv("PIPER_LOG_FORMAT", "json")
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\nserver:\n  http_addr: ':1234'\n"))
	if _, err := l.Load(); err != nil {
		t.Fatal(err)
	}
	sources := l.Sources()
	if sources["log.format"] != "environment" || sources["server.http_addr"] != "config" || sources["server.data_dir"] != "default" {
		t.Fatalf("unexpected sources: %#v", sources)
	}
}

func TestLoaderRejectsUnknownAndMissingVersion(t *testing.T) {
	for _, body := range []string{"version: 4\nworker:\n  capabilities:\n    notebook:\n      port_rang: 8888-9900\n", "worker: {}\n"} {
		l := NewLoader()
		l.SetConfigFile(writeConfig(t, body))
		if _, err := l.Load(); err == nil {
			t.Fatalf("expected error for %q", body)
		}
	}
}

func TestLoaderUnknownKeyIncludesFullPath(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\nruntime:\n  type: baremetal\n  baremetal:\n    bogus_field: true\n"))
	_, err := l.Load()
	if err == nil || !strings.Contains(err.Error(), "runtime.baremetal.bogus_field") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Every execution plane serves MCP; there is no switch to turn it on
// (docs/design/mcp-access-tokens.md).
func TestLoaderRejectsMCPEnabled(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\nmcp:\n  enabled: true\n"))
	_, err := l.Load()
	if err == nil || !strings.Contains(err.Error(), "unknown key mcp.enabled") {
		t.Fatalf("expected unknown key mcp.enabled, got: %v", err)
	}
}

// The owner of a project is fixed when it is created (POST /projects), so
// there is no config map that assigns or moves owners.
func TestLoaderRejectsHomeProjects(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\nhome:\n  projects:\n    image-training: member-gpu\n"))
	_, err := l.Load()
	if err == nil || !strings.Contains(err.Error(), "unknown key home.projects") {
		t.Fatalf("expected unknown key home.projects, got: %v", err)
	}
}

func TestLoaderRejectsVersion3AndRemovedKeys(t *testing.T) {
	for _, body := range []string{
		"version: 3\n",
		"version: 4\nserver:\n  run:\n    retries: 2\n",
		"version: 4\nworkers: {}\n",
		"version: 4\nworker:\n  pipeline: {}\n",
		"version: 4\nworker:\n  notebook: {}\n",
		"version: 4\nworker:\n  serving: {}\n",
		"version: 4\nworker:\n  gpus: [0]\n",
		"version: 4\nworker:\n  baremetal:\n    capabilities:\n      pipeline: {}\n",
		"version: 4\nworker:\n  docker:\n    capabilities:\n      notebook: {}\n",
		"version: 4\nworker:\n  k8s:\n    id: k8s-a\n",
		"version: 4\nworker:\n  k8s:\n    capabilities:\n      notebook: {}\n",
		"version: 4\nworker:\n  k8s:\n    pipeline_runner:\n      runner_image: piper/piper:latest\n",
		// S5a: one runtime.workload_url; server.workload_key replaces the token.
		"version: 4\nruntime:\n  type: docker\n  docker:\n    workload_url: http://x\n",
		"version: 4\nserver:\n  workload_token: t\n",
		// S6b: one database block per plane replaces server.db.driver/path/dsn.
		"version: 4\nserver:\n  db:\n    driver: sqlite\n",
		"version: 4\nserver:\n  db:\n    path: ./piper.db\n",
		"version: 4\nserver:\n  db:\n    dsn: postgres://x\n",
	} {
		l := NewLoader()
		l.SetConfigFile(writeConfig(t, body))
		if _, err := l.Load(); err == nil {
			t.Fatalf("expected removed config key to fail: %q", body)
		}
	}
}

func TestLoaderExplicitMissingFile(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := l.Load(); err == nil {
		t.Fatal("expected missing file error")
	}
}

func TestLoaderDecodesDatabasePlanes(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, "version: 4\nserver:\n  db:\n    control:\n      path: /data/control.db\n    execution:\n      driver: postgres\n      dsn: postgres://piper@db/piper\n"))
	cfg, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.DB.Control.Path != "/data/control.db" || cfg.Server.DB.Execution.Driver != "postgres" || cfg.Server.DB.Execution.DSN != "postgres://piper@db/piper" {
		t.Fatalf("server.db = %#v", cfg.Server.DB)
	}
}

// A control-plane-only Home loaded from a file validates: the loader
// decodes the runtime.docker and runtime.baremetal blocks it leaves out as
// pointers to zero, which configure nothing, so runtime is not reported
// as a configured execution-plane key. Setting a field inside such a
// block still is.
func TestLoaderControlPlaneOnlyHomeValidates(t *testing.T) {
	const home = "version: 4\nhome:\n  id: home-1\n  tunnel_addr: ':9090'\n  members:\n    member-1: token-1\n"
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, home))
	cfg, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateServer(cfg); err != nil {
		t.Fatalf("control-plane-only Home from a file rejected: %v", err)
	}

	l = NewLoader()
	l.SetConfigFile(writeConfig(t, home+"runtime:\n  docker:\n    network: bridge\n"))
	cfg, err = l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "runtime is an execution-plane key") {
		t.Fatalf("runtime.docker on a control-plane-only Home = %v, want rejected", err)
	}
}

// Labels are case-sensitive, and viper lowercases the keys of a map.
func TestLoaderKeepsPodTemplateKeys(t *testing.T) {
	l := NewLoader()
	l.SetConfigFile(writeConfig(t, `version: 4
runtime:
  type: k8s
  namespaces: [piper]
  in_cluster: true
  pod_template:
    spec:
      nodeSelector: {example.com/Pool: GPU}
`))
	cfg, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := manifest.ParseDefaultPodTemplate(cfg.Runtime.PodTemplate)
	if err != nil || tpl.Spec.NodeSelector["example.com/Pool"] != "GPU" {
		t.Fatalf("pod template = %+v, %v", tpl, err)
	}
	if err := validateRuntime(cfg); err != nil {
		t.Error(err)
	}
	cfg.Runtime.Type = RuntimeBaremetal
	if err := validateRuntime(cfg); err == nil {
		t.Error("a pod_template was taken without k8s")
	}
}

// A key that was replaced names the one to set instead, in the file and in the
// environment, where it would otherwise do nothing without a word.
func TestReplacedKeysNameTheNewOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "piper.yaml")
	if err := os.WriteFile(path, []byte("version: 4\nserver:\n  retention:\n    notebook_history_ttl: 24h\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewLoader()
	l.SetConfigFile(path)
	if _, err := l.Load(); err == nil || !strings.Contains(err.Error(), "record_ttl") {
		t.Errorf("file: %v", err)
	}
	t.Setenv("PIPER_SERVER_RETENTION_SERVICE_HISTORY_TTL", "24h")
	if _, err := NewLoader().Load(); err == nil || !strings.Contains(err.Error(), "record_ttl") {
		t.Errorf("environment: %v", err)
	}
}

func TestRetentionDefaultsAndRange(t *testing.T) {
	c := Defaults()
	if c.Server.Retention != (RetentionConfig{RecordTTL: 90 * 24 * time.Hour, AuditTTL: 365 * 24 * time.Hour}) {
		t.Errorf("defaults = %+v; runs must not be deleted before somebody says so", c.Server.Retention)
	}
	c.Runtime.Type = RuntimeDocker
	c.Server.Retention.RunTTL = -1
	if err := ValidateServer(c); err == nil || !strings.Contains(err.Error(), "run_ttl") {
		t.Errorf("negative: %v", err)
	}
}
