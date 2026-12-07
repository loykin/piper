package membertunnel

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

// Enrollment, key derivation and the tunnel's transport settings
// (docs/design/federation.md#trust-model).

// nonceSize is the length of each side's enrollment nonce.
const nonceSize = 32

// Keepalive of the tunnel connection. The Home pings an idle connection
// every keepaliveTime and drops it when a ping is not answered within
// keepaliveTimeout, so a Member whose host vanished stops holding its
// member id within keepaliveTime+keepaliveTimeout, and its restart, which
// dials every reconnectDelay, enrolls again (a second live enrollment is
// refused): within about 30 s.
const (
	keepaliveTime    = 15 * time.Second
	keepaliveTimeout = 10 * time.Second
	// keepaliveMinPing is the shortest client ping interval the Home
	// accepts; the Member pings every keepaliveTime.
	keepaliveMinPing = 10 * time.Second
	// reconnectDelay is how long a Member waits before it dials again.
	reconnectDelay = 5 * time.Second
)

// newNonce returns nonceSize random bytes.
func newNonce() []byte {
	nonce := make([]byte, nonceSize)
	_, _ = rand.Read(nonce) // crypto/rand.Read never fails (Go 1.24+).
	return nonce
}

// tokenMatches compares an enrollment token in constant time.
func tokenMatches(want, got string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// deriveDelegationKey derives one connection's delegation signing key from
// the enrollment token and both sides' nonces with HKDF-SHA256. The token
// is the HKDF secret only; it never keys an HMAC itself. Fresh nonces give
// every connection its own key, so a delegation signed for one connection
// does not verify on another.
func deriveDelegationKey(token string, memberNonce, homeNonce []byte, homeID, memberID string) (string, error) {
	if len(memberNonce) != nonceSize || len(homeNonce) != nonceSize {
		return "", fmt.Errorf("membertunnel: enrollment nonce must be %d bytes", nonceSize)
	}
	salt := append(append([]byte(nil), memberNonce...), homeNonce...)
	info := fmt.Sprintf("piper-member-delegation-key-v1|%d:%s|%d:%s", len(homeID), homeID, len(memberID), memberID)
	key, err := hkdf.Key(sha256.New, []byte(token), salt, info, 32)
	if err != nil {
		return "", fmt.Errorf("membertunnel: derive delegation key: %w", err)
	}
	return hex.EncodeToString(key), nil
}

// ServerOptions are the gRPC server options of the Home's tunnel listener:
// TLS with the installation's certificate (server.tls; there is no
// plaintext tunnel) and keepalive.
func ServerOptions(certFile, keyFile string) ([]grpc.ServerOption, error) {
	return serverOptions(certFile, keyFile, keepaliveTime, keepaliveTimeout)
}

func serverOptions(certFile, keyFile string, pingEvery, pingTimeout time.Duration) ([]grpc.ServerOption, error) {
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("membertunnel: load tunnel TLS certificate: %w", err)
	}
	return []grpc.ServerOption{
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: pingEvery, Timeout: pingTimeout}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: keepaliveMinPing, PermitWithoutStream: true}),
	}, nil
}

// clientDialOptions are the Member's dial options: TLS verified against the
// system roots, or against caFile (a PEM bundle) when set, and keepalive.
func clientDialOptions(serverName, caFile string) ([]grpc.DialOption, error) {
	cfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("membertunnel: read home.ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("membertunnel: home.ca_file %s holds no PEM certificate", caFile)
		}
		cfg.RootCAs = pool
	}
	return []grpc.DialOption{
		grpc.WithTransportCredentials(credentials.NewTLS(cfg)),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: keepaliveTime, Timeout: keepaliveTimeout, PermitWithoutStream: true}),
	}, nil
}
