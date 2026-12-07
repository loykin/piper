package membertunnel

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Home generates its tunnel certificate once and reuses it on restart;
// the key is owner-only.
func TestLoadOrCreateCertificatePersistsAcrossRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	first, created, err := LoadOrCreateCertificate(dir)
	if err != nil || !created {
		t.Fatalf("first start: created=%v err=%v", created, err)
	}
	info, err := os.Stat(filepath.Join(dir, KeyFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", info, err)
	}
	second, created, err := LoadOrCreateCertificate(dir)
	if err != nil || created {
		t.Fatalf("restart: created=%v err=%v", created, err)
	}
	if !bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Fatal("the restarted Home serves another certificate")
	}
}

// A key others can read, or a certificate without its key, is refused
// rather than replaced.
func TestLoadOrCreateCertificateRefusesUnsafeState(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := LoadOrCreateCertificate(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, KeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateCertificate(dir); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("group-readable key: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, KeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateCertificate(dir); err == nil || !strings.Contains(err.Error(), "only one of") {
		t.Fatalf("certificate without key: %v", err)
	}
}
