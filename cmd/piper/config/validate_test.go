package config

import (
	"strings"
	"testing"
	"time"
)

func TestValidateServerAllowsRuntimeGeneratedSecrets(t *testing.T) {
	baremetal := RuntimeConfig{Type: InfrastructureBaremetal}
	if err := ValidateServer(RootConfig{Runtime: baremetal}); err != nil {
		t.Fatalf("runtime-generated secrets rejected: %v", err)
	}
	if err := ValidateServer(RootConfig{Runtime: baremetal, Server: ServerConfig{AllowInsecureTrustedMode: true}}); err != nil {
		t.Fatalf("explicit trusted mode rejected: %v", err)
	}
	if err := ValidateServer(RootConfig{Runtime: baremetal, Server: ServerConfig{AuthSigningKey: "test-signing-key"}}); err != nil {
		t.Fatalf("signing key rejected: %v", err)
	}
}

func TestValidateServerRejectsInvalidStatsConfig(t *testing.T) {
	base := RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal}}

	negative := base
	negative.Stats.Logs.Retention = -time.Second
	if err := ValidateServer(negative); err == nil || !strings.Contains(err.Error(), "stats.logs.retention") {
		t.Fatalf("unexpected negative retention error: %v", err)
	}

	external := base
	external.Stats.Logs.URL = "loki://stats.example.com"
	if err := ValidateServer(external); err == nil || !strings.Contains(err.Error(), "unsupported scheme") {
		t.Fatalf("unexpected Loki URL error: %v", err)
	}
	valid := base
	valid.Stats.Logs.URL = "elasticsearch://stats.example.com/piper"
	if err := ValidateServer(valid); err != nil {
		t.Fatalf("valid external URL rejected: %v", err)
	}
}

func TestValidateServerRejectsInvalidNotebookExecutionAndMCP(t *testing.T) {
	base := RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal}}
	invalidPolicy := base
	invalidPolicy.NotebookExecution.MCPPolicy = "always"
	if err := ValidateServer(invalidPolicy); err == nil || !strings.Contains(err.Error(), "notebook_execution.mcp_policy") {
		t.Fatalf("unexpected policy error: %v", err)
	}
	invalidLimit := base
	invalidLimit.NotebookExecution.MaxQueuedPerProject = -1
	if err := ValidateServer(invalidLimit); err == nil || !strings.Contains(err.Error(), "concurrency limits") {
		t.Fatalf("unexpected limit error: %v", err)
	}
	missingOrigin := base
	missingOrigin.MCP.Enabled = true
	if err := ValidateServer(missingOrigin); err == nil || !strings.Contains(err.Error(), "allowed_origins") {
		t.Fatalf("unexpected MCP origin error: %v", err)
	}
}

func TestValidateServerRejectsInvalidOutboundPolicy(t *testing.T) {
	cfg := RootConfig{Storage: StorageConfig{URL: "s3://bucket"}, Runtime: RuntimeConfig{Type: InfrastructureBaremetal}}
	cfg.Outbound.TrustedCIDRs = []string{"not-a-cidr"}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "outbound.trusted_cidrs") {
		t.Fatalf("expected outbound.trusted_cidrs error, got: %v", err)
	}
}

func TestValidateServerAcceptsK8sRuntime(t *testing.T) {
	cfg := RootConfig{
		Storage: StorageConfig{URL: "s3://bucket"},
		Runtime: RuntimeConfig{Type: InfrastructureK8s, InCluster: true, Namespaces: []string{"piper"}},
	}
	if err := ValidateServer(cfg); err != nil {
		t.Fatalf("K8s runtime rejected: %v", err)
	}
}

func TestValidateDeploymentMemberRequiresHomeFields(t *testing.T) {
	base := RootConfig{
		Storage:    StorageConfig{URL: "s3://bucket"},
		Deployment: DeploymentConfig{Mode: DeploymentModeMember},
		Runtime:    RuntimeConfig{Type: InfrastructureBaremetal},
	}
	if err := ValidateServer(base); err == nil || !strings.Contains(err.Error(), "home.id") {
		t.Fatalf("expected home.id error, got: %v", err)
	}
	base.Home.ID = "home-1"
	if err := ValidateServer(base); err == nil || !strings.Contains(err.Error(), "home.url") {
		t.Fatalf("expected home.url error, got: %v", err)
	}
	base.Home.URL = "https://home.example.com"
	if err := ValidateServer(base); err == nil || !strings.Contains(err.Error(), "home.enrollment_token") {
		t.Fatalf("expected home.enrollment_token error, got: %v", err)
	}
}

func TestValidateDeploymentMemberRequiresRuntimeType(t *testing.T) {
	cfg := RootConfig{
		Storage:    StorageConfig{URL: "s3://bucket"},
		Deployment: DeploymentConfig{Mode: DeploymentModeMember},
		Home:       HomeConfig{ID: "home-1", URL: "https://home.example.com", EnrollmentToken: "secret"},
	}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "runtime.type") {
		t.Fatalf("expected runtime.type error, got: %v", err)
	}
}

func TestValidateDeploymentMemberAccepted(t *testing.T) {
	cfg := RootConfig{
		Storage:    StorageConfig{URL: "s3://bucket"},
		Deployment: DeploymentConfig{Mode: DeploymentModeMember, MemberID: "member-1"},
		Home:       HomeConfig{ID: "home-1", URL: "https://home.example.com", EnrollmentToken: "secret"},
		Runtime:    RuntimeConfig{Type: InfrastructureBaremetal},
	}
	if err := ValidateServer(cfg); err != nil {
		t.Fatalf("valid member config rejected: %v", err)
	}
}

// A Member serves no control listener, so server.http_addr is rejected;
// its workload listener is runtime.workload_addr.
func TestValidateDeploymentMemberRejectsHTTPAddr(t *testing.T) {
	cfg := RootConfig{
		Deployment: DeploymentConfig{Mode: DeploymentModeMember, MemberID: "member-1"},
		Home:       HomeConfig{ID: "home-1", URL: "https://home.example.com", EnrollmentToken: "secret"},
		Runtime:    RuntimeConfig{Type: InfrastructureBaremetal, WorkloadAddr: ":9000"},
		Server:     ServerConfig{HTTPAddr: ":8080"},
	}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "server.http_addr") {
		t.Fatalf("expected server.http_addr rejection, got: %v", err)
	}
	cfg.Server.HTTPAddr = ""
	if err := ValidateServer(cfg); err != nil {
		t.Fatalf("member with runtime.workload_addr rejected: %v", err)
	}
}

// In the Home process both listeners run, so their addresses must differ,
// including against server.http_addr's default.
func TestValidateHomeRejectsWorkloadAddrEqualToHTTPAddr(t *testing.T) {
	for _, tc := range []struct{ http, workload string }{
		{":9000", ":9000"},
		{"", DefaultHTTPAddr},
	} {
		cfg := RootConfig{
			Runtime: RuntimeConfig{Type: InfrastructureBaremetal, WorkloadAddr: tc.workload},
			Server:  ServerConfig{HTTPAddr: tc.http},
		}
		if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "runtime.workload_addr must differ") {
			t.Fatalf("http=%q workload=%q: expected address clash error, got: %v", tc.http, tc.workload, err)
		}
	}
	cfg := RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal, WorkloadAddr: DefaultWorkloadAddr}}
	if err := ValidateServer(cfg); err != nil {
		t.Fatalf("default addresses rejected: %v", err)
	}
}

// A Member's home.url is https or http (for a Home with
// home.allow_insecure_tunnel); home.ca_file needs https.
func TestValidateDeploymentMemberHomeURL(t *testing.T) {
	member := func(homeURL, caFile string) RootConfig {
		return RootConfig{
			Storage:    StorageConfig{URL: "s3://bucket"},
			Deployment: DeploymentConfig{Mode: DeploymentModeMember, MemberID: "member-1"},
			Home:       HomeConfig{ID: "home-1", URL: homeURL, EnrollmentToken: "secret", CAFile: caFile},
			Runtime:    RuntimeConfig{Type: InfrastructureBaremetal},
		}
	}
	for _, homeURL := range []string{"https://home.example.com:9090", "http://home.example.com:9090"} {
		if err := ValidateServer(member(homeURL, "")); err != nil {
			t.Errorf("%s rejected: %v", homeURL, err)
		}
	}
	if err := ValidateServer(member("grpc://home.example.com", "")); err == nil || !strings.Contains(err.Error(), "https or http URL") {
		t.Errorf("grpc scheme: %v", err)
	}
	if err := ValidateServer(member("https://home.example.com", "ca.crt")); err != nil {
		t.Errorf("https with ca_file rejected: %v", err)
	}
	if err := ValidateServer(member("http://home.example.com", "ca.crt")); err == nil || !strings.Contains(err.Error(), "home.ca_file needs an https") {
		t.Errorf("http with ca_file: %v", err)
	}
}

func TestValidateDeploymentRejectsUnknownMode(t *testing.T) {
	cfg := RootConfig{
		Runtime:    RuntimeConfig{Type: InfrastructureBaremetal},
		Deployment: DeploymentConfig{Mode: "bogus"},
	}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "deployment.mode") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateDeploymentHomeFederation(t *testing.T) {
	base := RootConfig{
		Storage:    StorageConfig{URL: "s3://bucket"},
		Runtime:    RuntimeConfig{Type: InfrastructureBaremetal},
		Deployment: DeploymentConfig{Mode: DeploymentModeHome},
	}
	base.Home.Members = map[string]string{"member-1": "token-1"}
	if err := ValidateServer(base); err == nil || !strings.Contains(err.Error(), "home.tunnel_addr") {
		t.Fatalf("expected tunnel_addr error, got: %v", err)
	}
	base.Home.TunnelAddr = ":9090"
	if err := ValidateServer(base); err == nil || !strings.Contains(err.Error(), "home.id") {
		t.Fatalf("expected home.id error, got: %v", err)
	}
	base.Home.ID = "home-1"
	// No server.tls: the Home generates its tunnel certificate.
	if err := ValidateServer(base); err != nil {
		t.Fatalf("valid home federation config rejected: %v", err)
	}
	base.Home.AllowInsecureTunnel = true
	if err := ValidateServer(base); err != nil {
		t.Fatalf("plaintext tunnel rejected: %v", err)
	}
	base.Home.TunnelAddr, base.Home.Members = "", nil
	if err := ValidateServer(base); err == nil || !strings.Contains(err.Error(), "home.allow_insecure_tunnel needs home.tunnel_addr") {
		t.Fatalf("allow_insecure_tunnel without a tunnel: %v", err)
	}
}

func TestValidateDeploymentHomeTunnelRequiresMembers(t *testing.T) {
	cfg := RootConfig{
		Storage: StorageConfig{URL: "s3://bucket"},
		Runtime: RuntimeConfig{Type: InfrastructureBaremetal},
		Home:    HomeConfig{ID: "home-1", TunnelAddr: ":9090"},
	}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "home.members") {
		t.Fatalf("expected home.members error, got: %v", err)
	}
}

func TestRuntimeConfigLoadsFromFile(t *testing.T) {
	loader := NewLoader()
	loader.SetConfigFile(writeConfig(t, `version: 4
storage:
  url: s3://bucket
runtime:
  type: k8s
  namespaces: [piper]
  in_cluster: true
  pipeline_runner:
    image: piper:test
    image_pull_policy: Never
`))
	cfg, err := loader.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateServer(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.PipelineRunner.Image != "piper:test" {
		t.Fatalf("pipeline runner image = %q", cfg.Runtime.PipelineRunner.Image)
	}
}

// notebook.port_range must not contain a port this server listens on, or a
// notebook published there shadows that listener.
func TestValidateNotebookPortRangeExcludesListenerPorts(t *testing.T) {
	member := func(c RootConfig) RootConfig {
		c.Deployment = DeploymentConfig{Mode: DeploymentModeMember, MemberID: "m"}
		c.Home = HomeConfig{ID: "h", URL: "https://home.example.com", EnrollmentToken: "t"}
		return c
	}
	for _, tc := range []struct {
		name string
		cfg  RootConfig
		want string
	}{
		{"workload port in range", RootConfig{Runtime: RuntimeConfig{Type: InfrastructureDocker, WorkloadAddr: ":9001"}, Notebook: NotebookConfig{PortRange: "9000-9010"}}, "runtime.workload_addr port 9001"},
		{"default workload port in range", RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal}, Notebook: NotebookConfig{PortRange: "8081-8090"}}, "runtime.workload_addr port 8081"},
		{"http port in range", RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal, WorkloadAddr: ":7000"}, Server: ServerConfig{HTTPAddr: "127.0.0.1:9005"}, Notebook: NotebookConfig{PortRange: "9000-9010"}}, "server.http_addr port 9005"},
		{"default http port in range", RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal, WorkloadAddr: ":7000"}, Notebook: NotebookConfig{PortRange: "8000-8100"}}, "server.http_addr port 8080"},
		{"member workload port in range", member(RootConfig{Runtime: RuntimeConfig{Type: InfrastructureDocker, WorkloadAddr: ":9002"}, Notebook: NotebookConfig{PortRange: "9000-9010"}}), "runtime.workload_addr port 9002"},
		{"malformed range", RootConfig{Runtime: RuntimeConfig{Type: InfrastructureDocker}, Notebook: NotebookConfig{PortRange: "9010-9000"}}, "notebook.port_range must be START-END"},
	} {
		if err := ValidateServer(tc.cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	for _, cfg := range []RootConfig{
		{Runtime: RuntimeConfig{Type: InfrastructureBaremetal}, Notebook: NotebookConfig{PortRange: "8888-9900"}},
		// A member has no control listener, so :8080 inside the range is fine.
		member(RootConfig{Runtime: RuntimeConfig{Type: InfrastructureDocker, WorkloadAddr: ":7000"}, Notebook: NotebookConfig{PortRange: "8000-8100"}}),
		// k8s notebooks use a fixed in-pod port; port_range does not apply.
		{Runtime: RuntimeConfig{Type: InfrastructureK8s, InCluster: true, Namespaces: []string{"ns"}}, Notebook: NotebookConfig{PortRange: "8000-8100"}},
	} {
		if err := ValidateServer(cfg); err != nil {
			t.Errorf("valid config rejected: %v", err)
		}
	}
}

func TestValidateDatabasePlanes(t *testing.T) {
	base := RootConfig{Runtime: RuntimeConfig{Type: InfrastructureBaremetal}}
	for _, tc := range []struct {
		name string
		db   DBConfig
		want string
	}{
		{"unknown driver", DBConfig{Control: DatabaseConfig{Driver: "mysql"}}, "server.db.control.driver"},
		{"postgres without dsn", DBConfig{Execution: DatabaseConfig{Driver: "postgres"}}, "server.db.execution.dsn"},
		{"postgres with path", DBConfig{Execution: DatabaseConfig{Driver: "postgres", DSN: "postgres://x", Path: "/x"}}, "server.db.execution.path"},
		{"sqlite with dsn", DBConfig{Control: DatabaseConfig{DSN: "postgres://x"}}, "server.db.control.dsn"},
	} {
		cfg := base
		cfg.Server.DB = tc.db
		if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
	shared := base
	shared.Server.DB = DBConfig{
		Control:   DatabaseConfig{Driver: "postgres", DSN: "postgres://piper@db/piper"},
		Execution: DatabaseConfig{Driver: "postgres", DSN: "postgres://piper@db/piper"},
	}
	if err := ValidateServer(shared); err != nil {
		t.Fatalf("one shared DSN for both planes rejected: %v", err)
	}
}

// A Member opens only the execution database.
func TestValidateDeploymentMemberRejectsControlDatabase(t *testing.T) {
	cfg := RootConfig{
		Storage:    StorageConfig{URL: "s3://bucket"},
		Deployment: DeploymentConfig{Mode: DeploymentModeMember, MemberID: "member-1"},
		Home:       HomeConfig{ID: "home-1", URL: "https://home.example.com", EnrollmentToken: "secret"},
		Runtime:    RuntimeConfig{Type: InfrastructureBaremetal},
		Server:     ServerConfig{DB: DBConfig{Control: DatabaseConfig{Path: "/data/control.db"}}},
	}
	if err := ValidateServer(cfg); err == nil || !strings.Contains(err.Error(), "server.db.control") {
		t.Fatalf("expected server.db.control rejection, got: %v", err)
	}
	cfg.Server.DB = DBConfig{Execution: DatabaseConfig{Path: "/data/execution.db"}}
	if err := ValidateServer(cfg); err != nil {
		t.Fatalf("member with only server.db.execution rejected: %v", err)
	}
}

// controlOnlyHome is a valid Home without a runtime: loader defaults, a
// tunnel and one Member.
func controlOnlyHome() RootConfig {
	c := Defaults()
	c.Home = HomeConfig{ID: "home-1", TunnelAddr: ":9090", Members: map[string]string{"member-1": "token-1"}}
	return c
}

// A Home without runtime.type has no Local Member: it needs a tunnel and at
// least one Member, and rejects every execution-plane key.
func TestValidateControlPlaneOnlyHome(t *testing.T) {
	if err := ValidateServer(controlOnlyHome()); err != nil {
		t.Fatalf("valid control-plane-only Home rejected: %v", err)
	}
	withControlKeys := controlOnlyHome()
	withControlKeys.Server.AuthSigningKey = "key"
	withControlKeys.Server.HTTPAddr = ":8443"
	withControlKeys.MCP.AllowedOrigins = []string{"https://piper.example.com"}
	if err := ValidateServer(withControlKeys); err != nil {
		t.Fatalf("control-plane keys rejected on a Home: %v", err)
	}

	noMembers := Defaults()
	if err := ValidateServer(noMembers); err == nil || !strings.Contains(err.Error(), "needs at least one Member") {
		t.Fatalf("Home without runtime or Members: %v", err)
	}
	noTunnel := controlOnlyHome()
	noTunnel.Home.TunnelAddr = ""
	if err := ValidateServer(noTunnel); err == nil || !strings.Contains(err.Error(), "home.tunnel_addr") {
		t.Fatalf("Home without runtime or tunnel: %v", err)
	}

	for key, set := range map[string]func(*RootConfig){
		"storage":                       func(c *RootConfig) { c.Storage.URL = "s3://bucket" },
		"stats":                         func(c *RootConfig) { c.Stats.Logs.Retention = time.Hour },
		"notebook":                      func(c *RootConfig) { c.Notebook.PortRange = "9000-9100" },
		"outbound":                      func(c *RootConfig) { c.Outbound.AllowHTTP = true },
		"runtime":                       func(c *RootConfig) { c.Runtime.WorkloadAddr = ":9999" },
		"mcp.enabled":                   func(c *RootConfig) { c.MCP.Enabled = true; c.MCP.AllowedOrigins = []string{"https://x"} },
		"mcp.session_ttl":               func(c *RootConfig) { c.MCP.SessionTTL = time.Minute },
		"server.workload_key":           func(c *RootConfig) { c.Server.WorkloadKey = "key" },
		"server.secret_encryption_key":  func(c *RootConfig) { c.Server.SecretEncryptionKey = "key" },
		"server.allow_insecure_dev_key": func(c *RootConfig) { c.Server.AllowInsecureDevKey = true },
		"server.db.execution":           func(c *RootConfig) { c.Server.DB.Execution.Path = "x.db" },
	} {
		c := controlOnlyHome()
		set(&c)
		if err := ValidateServer(c); err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "execution-plane key") {
			t.Errorf("%s on a Home without a runtime: %v", key, err)
		}
	}
}

// A Member runs only the execution plane and rejects every control-plane
// key.
func TestValidateMemberRejectsControlPlaneKeys(t *testing.T) {
	member := func() RootConfig {
		c := Defaults()
		c.Runtime.Type = InfrastructureBaremetal
		c.Deployment = DeploymentConfig{Mode: DeploymentModeMember, MemberID: "member-1"}
		c.Home = HomeConfig{ID: "home-1", URL: "https://home:9090", EnrollmentToken: "token"}
		return c
	}
	if err := ValidateServer(member()); err != nil {
		t.Fatalf("valid Member rejected: %v", err)
	}
	for key, set := range map[string]func(*RootConfig){
		"server.http_addr":                   func(c *RootConfig) { c.Server.HTTPAddr = ":8080" },
		"server.auth_signing_key":            func(c *RootConfig) { c.Server.AuthSigningKey = "key" },
		"server.allow_insecure_trusted_mode": func(c *RootConfig) { c.Server.AllowInsecureTrustedMode = true },
		"server.db.control":                  func(c *RootConfig) { c.Server.DB.Control.Path = "x.db" },
		"home.tunnel_addr":                   func(c *RootConfig) { c.Home.TunnelAddr = ":9090" },
		"home.members":                       func(c *RootConfig) { c.Home.Members = map[string]string{"m": "t"} },
		"home.allow_insecure_tunnel":         func(c *RootConfig) { c.Home.AllowInsecureTunnel = true },
		"mcp.allowed_origins":                func(c *RootConfig) { c.MCP.AllowedOrigins = []string{"https://x"} },
		"mcp.allowed_hosts":                  func(c *RootConfig) { c.MCP.AllowedHosts = []string{"x"} },
	} {
		c := member()
		set(&c)
		if err := ValidateServer(c); err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "control-plane key") {
			t.Errorf("%s on a Member: %v", key, err)
		}
	}
	// An enabled MCP endpoint on a Member is the execution half; the
	// Origin allowlist is its Home's.
	mcp := member()
	mcp.MCP.Enabled = true
	if err := ValidateServer(mcp); err != nil {
		t.Fatalf("Member with mcp.enabled rejected: %v", err)
	}
}
