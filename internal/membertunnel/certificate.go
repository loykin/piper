package membertunnel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Files of the Home's generated tunnel certificate in server.data_dir.
const (
	CertificateFile = ".tunnel-tls.crt"
	KeyFile         = ".tunnel-tls.key"
)

// certificateLifetime is the validity of a generated tunnel certificate.
// A Member without home.ca_file does not verify the chain, so expiry
// matters only to a Member that pins the generated certificate with
// home.ca_file.
const certificateLifetime = 10 * 365 * 24 * time.Hour

// LoadOrCreateCertificate returns the Home's tunnel certificate kept in
// dir (server.data_dir), generating a self-signed ECDSA P-256 certificate
// and its key the first time; created reports that it did. The Home uses
// it when server.tls is not configured, so a tunnel needs no certificate
// set up by the operator: a Member without home.ca_file authenticates the
// Home by the channel-bound enrollment proof, not by this certificate. Its
// names are localhost, the loopback addresses and the host name, so a
// Member can also pin it with home.ca_file when it dials one of those.
func LoadOrCreateCertificate(dir string) (certificate tls.Certificate, created bool, err error) {
	certPath, keyPath := filepath.Join(dir, CertificateFile), filepath.Join(dir, KeyFile)
	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	switch {
	case certErr == nil && keyErr == nil:
		if err := requireOwnerOnly(keyPath); err != nil {
			return tls.Certificate{}, false, err
		}
		certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return tls.Certificate{}, false, fmt.Errorf("membertunnel: load tunnel certificate: %w", err)
		}
		return certificate, false, nil
	case errors.Is(certErr, os.ErrNotExist) && errors.Is(keyErr, os.ErrNotExist):
	case certErr != nil && !errors.Is(certErr, os.ErrNotExist):
		return tls.Certificate{}, false, fmt.Errorf("membertunnel: inspect tunnel certificate: %w", certErr)
	case keyErr != nil && !errors.Is(keyErr, os.ErrNotExist):
		return tls.Certificate{}, false, fmt.Errorf("membertunnel: inspect tunnel key: %w", keyErr)
	default:
		return tls.Certificate{}, false, fmt.Errorf("membertunnel: only one of %s and %s exists; remove it to generate a new tunnel certificate", certPath, keyPath)
	}

	certPEM, keyPEM, err := selfSignedCertificate()
	if err != nil {
		return tls.Certificate{}, false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, false, fmt.Errorf("membertunnel: create data directory for the tunnel certificate: %w", err)
	}
	// The key goes first, so a crash in between leaves no certificate
	// without its key; a lone key is reported above.
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, false, err
	}
	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, false, err
	}
	certificate, err = tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, false, fmt.Errorf("membertunnel: load generated tunnel certificate: %w", err)
	}
	return certificate, true, nil
}

func selfSignedCertificate() (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("membertunnel: generate tunnel key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, fmt.Errorf("membertunnel: generate certificate serial: %w", err)
	}
	names := []string{"localhost"}
	if host, err := os.Hostname(); err == nil && host != "" && host != "localhost" {
		names = append(names, host)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "piper home tunnel"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certificateLifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              names,
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("membertunnel: create tunnel certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("membertunnel: encode tunnel key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

// requireOwnerOnly refuses a key file other users can read.
func requireOwnerOnly(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("membertunnel: inspect tunnel key: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("membertunnel: tunnel key %q must be a regular file", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("membertunnel: tunnel key %q permissions must not allow group or other access (use chmod 600)", path)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("membertunnel: create %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("membertunnel: write %s: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("membertunnel: write %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("membertunnel: install %s: %w", path, err)
	}
	return nil
}
