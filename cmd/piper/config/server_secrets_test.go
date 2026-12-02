package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureServerSecretsGeneratesAndReusesKeys(t *testing.T) {
	dataDir := t.TempDir()
	first := RootConfig{Server: ServerConfig{DataDir: dataDir}}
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

	second := RootConfig{Server: ServerConfig{DataDir: dataDir}}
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
	cfg := RootConfig{Server: ServerConfig{DataDir: dataDir}}
	if _, err := EnsureServerSecrets(&cfg); err == nil {
		t.Fatal("expected insecure file permissions to be rejected")
	}
}

func TestEnsureServerSecretsGeneratesWorkloadToken(t *testing.T) {
	dataDir := t.TempDir()
	first := RootConfig{Server: ServerConfig{DataDir: dataDir}}
	if _, err := EnsureServerSecrets(&first); err != nil {
		t.Fatal(err)
	}
	if first.Server.WorkloadToken == "" {
		t.Fatal("authenticated server must get a workload token")
	}
	second := RootConfig{Server: ServerConfig{DataDir: dataDir}}
	if _, err := EnsureServerSecrets(&second); err != nil {
		t.Fatal(err)
	}
	if second.Server.WorkloadToken != first.Server.WorkloadToken {
		t.Fatal("workload token changed across restarts")
	}
}

func TestEnsureServerSecretsAddsWorkloadTokenToExistingFile(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, ServerSecretsFilename)
	if err := os.WriteFile(path, []byte("version: 1\nauth_signing_key: auth\nsecret_encryption_key: enc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := RootConfig{Server: ServerConfig{DataDir: dataDir}}
	result, err := EnsureServerSecrets(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Generated || cfg.Server.WorkloadToken == "" {
		t.Fatalf("expected workload token to be added, result=%+v", result)
	}
	if cfg.Server.AuthSigningKey != "auth" || cfg.Server.SecretEncryptionKey != "enc" {
		t.Fatal("existing keys must be kept")
	}
}

func TestEnsureServerSecretsWorkloadTokenExplicitAndTrusted(t *testing.T) {
	explicit := RootConfig{Server: ServerConfig{DataDir: t.TempDir(), WorkloadToken: "explicit"}}
	if _, err := EnsureServerSecrets(&explicit); err != nil {
		t.Fatal(err)
	}
	if explicit.Server.WorkloadToken != "explicit" {
		t.Fatalf("explicit workload token overridden: %q", explicit.Server.WorkloadToken)
	}

	trusted := RootConfig{Server: ServerConfig{DataDir: t.TempDir(), AllowInsecureTrustedMode: true, AllowInsecureDevKey: true}}
	if _, err := EnsureServerSecrets(&trusted); err != nil {
		t.Fatal(err)
	}
	if trusted.Server.WorkloadToken != "" {
		t.Fatal("trusted mode must not generate a workload token")
	}
}
