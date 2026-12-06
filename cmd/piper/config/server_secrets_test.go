package config

import (
	"os"
	"path/filepath"
	"testing"
)

// baremetal is a runtime block: the process runs an execution plane.
var baremetal = RuntimeConfig{Type: "baremetal"}

func TestEnsureServerSecretsGeneratesAndReusesKeys(t *testing.T) {
	dataDir := t.TempDir()
	first := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: dataDir}}
	result, err := EnsureServerSecrets(&first)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Generated {
		t.Fatal("expected secrets to be generated")
	}
	if first.Server.AuthSigningKey == "" || first.Server.SecretEncryptionKey == "" {
		t.Fatal("generated keys were not applied")
	}

	info, err := os.Stat(filepath.Join(dataDir, ServerSecretsFilename))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("secret file mode = %o, want 600", got)
	}

	second := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: dataDir}}
	result, err = EnsureServerSecrets(&second)
	if err != nil {
		t.Fatal(err)
	}
	if result.Generated {
		t.Fatal("existing secrets should be reused")
	}
	if second.Server.AuthSigningKey != first.Server.AuthSigningKey ||
		second.Server.SecretEncryptionKey != first.Server.SecretEncryptionKey {
		t.Fatal("server keys changed across restarts")
	}
}

func TestEnsureServerSecretsHonorsExplicitAndInsecureSettings(t *testing.T) {
	dataDir := t.TempDir()
	cfg := RootConfig{Server: ServerConfig{
		DataDir:                  dataDir,
		AuthSigningKey:           "explicit-auth-key",
		SecretEncryptionKey:      "explicit-encryption-key",
		WorkloadKey:              "explicit-workload-key",
		MetricsToken:             "explicit-metrics-token",
		AllowInsecureTrustedMode: true,
		AllowInsecureDevKey:      true,
	}}
	result, err := EnsureServerSecrets(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if result.Path != "" || result.Generated {
		t.Fatalf("unexpected secret file result: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(dataDir, ServerSecretsFilename)); !os.IsNotExist(err) {
		t.Fatalf("secret file should not exist, got %v", err)
	}
}

func TestEnsureServerSecretsRejectsExposedFile(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, ServerSecretsFilename)
	if err := os.WriteFile(path, []byte("version: 1\nauth_signing_key: key\nsecret_encryption_key: key\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: dataDir}}
	if _, err := EnsureServerSecrets(&cfg); err == nil {
		t.Fatal("expected insecure file permissions to be rejected")
	}
}

func TestEnsureServerSecretsGeneratesWorkloadKeyAndMetricsToken(t *testing.T) {
	dataDir := t.TempDir()
	first := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: dataDir}}
	if _, err := EnsureServerSecrets(&first); err != nil {
		t.Fatal(err)
	}
	if first.Server.WorkloadKey == "" || first.Server.MetricsToken == "" {
		t.Fatal("server must get a workload key and a metrics token")
	}
	second := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: dataDir}}
	if _, err := EnsureServerSecrets(&second); err != nil {
		t.Fatal(err)
	}
	if second.Server.WorkloadKey != first.Server.WorkloadKey || second.Server.MetricsToken != first.Server.MetricsToken {
		t.Fatal("workload key or metrics token changed across restarts")
	}
}

func TestEnsureServerSecretsAddsWorkloadKeyToExistingFile(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, ServerSecretsFilename)
	if err := os.WriteFile(path, []byte("version: 1\nauth_signing_key: auth\nsecret_encryption_key: enc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: dataDir}}
	result, err := EnsureServerSecrets(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Generated || cfg.Server.WorkloadKey == "" || cfg.Server.MetricsToken == "" {
		t.Fatalf("expected workload key and metrics token to be added, result=%+v", result)
	}
	if cfg.Server.AuthSigningKey != "auth" || cfg.Server.SecretEncryptionKey != "enc" {
		t.Fatal("existing keys must be kept")
	}
}

// The workload key is generated in trusted mode too: workload isolation does
// not depend on user auth (docs/design/project-isolation.md §6).
func TestEnsureServerSecretsWorkloadKeyExplicitAndTrusted(t *testing.T) {
	explicit := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: t.TempDir(), WorkloadKey: "explicit"}}
	if _, err := EnsureServerSecrets(&explicit); err != nil {
		t.Fatal(err)
	}
	if explicit.Server.WorkloadKey != "explicit" {
		t.Fatalf("explicit workload key overridden: %q", explicit.Server.WorkloadKey)
	}

	trusted := RootConfig{Runtime: baremetal, Server: ServerConfig{DataDir: t.TempDir(), AllowInsecureTrustedMode: true, AllowInsecureDevKey: true}}
	if _, err := EnsureServerSecrets(&trusted); err != nil {
		t.Fatal(err)
	}
	if trusted.Server.WorkloadKey == "" || trusted.Server.MetricsToken == "" {
		t.Fatal("trusted mode must generate a workload key and a metrics token")
	}
	if trusted.Server.AuthSigningKey != "" || trusted.Server.SecretEncryptionKey != "" {
		t.Fatal("trusted dev mode must not generate the auth signing or encryption key")
	}
}

// Each plane generates only its own keys: a Home without a runtime gets no
// encryption or workload key, a Member no auth signing key.
func TestEnsureServerSecretsPerPlane(t *testing.T) {
	home := RootConfig{Deployment: DeploymentConfig{Mode: DeploymentModeHome}, Server: ServerConfig{DataDir: t.TempDir()}}
	if _, err := EnsureServerSecrets(&home); err != nil {
		t.Fatal(err)
	}
	if home.Server.AuthSigningKey == "" || home.Server.MetricsToken == "" {
		t.Fatal("a control-plane-only Home needs an auth signing key and a metrics token")
	}
	if home.Server.SecretEncryptionKey != "" || home.Server.WorkloadKey != "" {
		t.Fatal("a control-plane-only Home must not generate execution-plane keys")
	}

	member := RootConfig{Deployment: DeploymentConfig{Mode: DeploymentModeMember}, Runtime: baremetal, Server: ServerConfig{DataDir: t.TempDir()}}
	if _, err := EnsureServerSecrets(&member); err != nil {
		t.Fatal(err)
	}
	if member.Server.SecretEncryptionKey == "" || member.Server.WorkloadKey == "" || member.Server.MetricsToken == "" {
		t.Fatal("a Member needs an encryption key, a workload key and a metrics token")
	}
	if member.Server.AuthSigningKey != "" {
		t.Fatal("a Member must not generate an auth signing key")
	}
}
