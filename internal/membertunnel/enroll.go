package membertunnel

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/peer"

	"github.com/loykin/piper/internal/agentpb"
)

// Enrollment, key derivation and the tunnel's transport settings
// (docs/design/federation.md#trust-model).

// nonceSize is the length of each side's enrollment nonce.
const nonceSize = 32

// exporterLabel and exporterSize are the TLS channel binding of RFC 9266
// (tls-exporter): 32 bytes of the TLS session's exported keying material
// with this label and an empty context.
const (
	exporterLabel = "EXPORTER-Channel-Binding"
	exporterSize  = 32
)

// MinTokenBytes is the enrollment token length below which a Home or a
// Member warns at startup. It counts the bytes of the configured string, so
// a token from `piper member token` (32 random bytes, base64url, 43
// characters) passes. A short token still works: it is the only secret of
// the enrollment proof, and a captured proof lets an attacker test guesses
// offline, so a guessable token is guessable.
const MinTokenBytes = 32

// NewToken returns a fresh enrollment token: 32 random bytes, base64url
// without padding.
func NewToken() string {
	token := make([]byte, 32)
	_, _ = rand.Read(token) // crypto/rand.Read never fails (Go 1.24+).
	return base64.RawURLEncoding.EncodeToString(token)
}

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

// enrollment is the transcript of one connection's enrollment: what both
// sides' proofs and the connection's delegation key are bound to.
type enrollment struct {
	homeID, memberID       string
	memberNonce, homeNonce []byte
	binding                agentpb.MemberChannelBinding
	// exporter is the TLS session's RFC 9266 exporter; empty when binding
	// is MEMBER_CHANNEL_BINDING_NONE.
	exporter []byte
}

// enrollmentSecrets are what one enrollment derives from the token.
type enrollmentSecrets struct {
	memberProof, homeProof []byte
	delegationKey          string
}

// derive computes both proofs and the delegation key of this enrollment.
//
//	th  = SHA-256(transcript)   length-prefixed: label, home_id, member_id,
//	                            Member nonce, Home nonce, binding, exporter
//	prk = HKDF-Extract(SHA-256, salt = th, secret = token)
//	member proof   = HKDF-Expand(prk, "piper member enrollment v1 member proof", 32)
//	home proof     = HKDF-Expand(prk, "piper member enrollment v1 home proof", 32)
//	delegation key = HKDF-Expand(prk, "piper member enrollment v1 delegation key", 32)
//
// The token is only the HKDF secret; it never keys an HMAC and never
// crosses the wire. Fresh nonces and the TLS exporter give every connection
// its own proofs and key.
func (e enrollment) derive(token string) (enrollmentSecrets, error) {
	if len(e.memberNonce) != nonceSize || len(e.homeNonce) != nonceSize {
		return enrollmentSecrets{}, fmt.Errorf("membertunnel: enrollment nonce must be %d bytes", nonceSize)
	}
	switch e.binding {
	case agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_TLS_EXPORTER:
		if len(e.exporter) != exporterSize {
			return enrollmentSecrets{}, fmt.Errorf("membertunnel: TLS channel binding must be %d bytes", exporterSize)
		}
	case agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_NONE:
		if len(e.exporter) != 0 {
			return enrollmentSecrets{}, fmt.Errorf("membertunnel: a plaintext enrollment carries no channel binding")
		}
	default:
		return enrollmentSecrets{}, fmt.Errorf("membertunnel: unknown channel binding %v", e.binding)
	}
	transcript := sha256.New()
	for _, field := range [][]byte{
		[]byte("piper member enrollment v1"),
		[]byte(e.homeID), []byte(e.memberID),
		e.memberNonce, e.homeNonce,
		[]byte(e.binding.String()), e.exporter,
	} {
		_ = binary.Write(transcript, binary.BigEndian, uint32(len(field)))
		transcript.Write(field)
	}
	prk, err := hkdf.Extract(sha256.New, []byte(token), transcript.Sum(nil))
	if err != nil {
		return enrollmentSecrets{}, fmt.Errorf("membertunnel: derive enrollment secrets: %w", err)
	}
	expand := func(label string) ([]byte, error) {
		return hkdf.Expand(sha256.New, prk, "piper member enrollment v1 "+label, 32)
	}
	var out enrollmentSecrets
	if out.memberProof, err = expand("member proof"); err != nil {
		return enrollmentSecrets{}, err
	}
	if out.homeProof, err = expand("home proof"); err != nil {
		return enrollmentSecrets{}, err
	}
	key, err := expand("delegation key")
	if err != nil {
		return enrollmentSecrets{}, err
	}
	out.delegationKey = hex.EncodeToString(key)
	return out, nil
}

// proofMatches compares a received proof with the expected one in constant
// time.
func proofMatches(want, got []byte) bool {
	return len(want) > 0 && hmac.Equal(want, got)
}

// tlsExporter returns the RFC 9266 channel binding of the TLS connection
// ctx belongs to (a gRPC stream context, client or server side), and false
// when the connection is plaintext.
func tlsExporter(ctx context.Context) ([]byte, bool, error) {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return nil, false, nil
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return nil, false, nil
	}
	exporter, err := info.State.ExportKeyingMaterial(exporterLabel, []byte{}, exporterSize)
	if err != nil {
		return nil, true, fmt.Errorf("membertunnel: TLS channel binding: %w", err)
	}
	return exporter, true, nil
}

// ServerOptions are the gRPC server options of a Home tunnel listener that
// serves TLS with certificate (server.tls, or the Home's generated
// tunnel certificate, LoadOrCreateCertificate), with keepalive.
func ServerOptions(certificate tls.Certificate) []grpc.ServerOption {
	return serverOptions(&certificate, keepaliveTime, keepaliveTimeout)
}

// InsecureServerOptions are the gRPC server options of a plaintext (h2c)
// Home tunnel listener, for home.allow_insecure_tunnel only: behind a
// TLS-terminating proxy or on a trusted network. Enrollment then has no
// channel binding (docs/design/federation.md#trust-model).
func InsecureServerOptions() []grpc.ServerOption {
	return serverOptions(nil, keepaliveTime, keepaliveTimeout)
}

func serverOptions(certificate *tls.Certificate, pingEvery, pingTimeout time.Duration) []grpc.ServerOption {
	options := []grpc.ServerOption{
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: pingEvery, Timeout: pingTimeout}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: keepaliveMinPing, PermitWithoutStream: true}),
	}
	if certificate != nil {
		options = append(options, grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{*certificate}, MinVersion: tls.VersionTLS12})))
	}
	return options
}

// clientDialOptions are the Member's dial options for home.url's scheme,
// with keepalive:
//
//   - http: plaintext (h2c). It reaches only a Home with
//     home.allow_insecure_tunnel; against a TLS listener the connection
//     fails.
//   - https with caFile (home.ca_file): TLS, the Home's certificate chain
//     and name verified against caFile, and the enrollment proofs bound to
//     the TLS session.
//   - https without caFile: TLS without certificate verification. The
//     Member authenticates the Home by the enrollment proof alone, which is
//     bound to this TLS session's exporter: a party that terminates TLS in
//     between neither knows the token nor shares the exporter, so it can
//     neither forge nor relay the Home's proof
//     (docs/design/federation.md#trust-model).
func clientDialOptions(scheme, serverName, caFile string) ([]grpc.DialOption, error) {
	options := []grpc.DialOption{
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: keepaliveTime, Timeout: keepaliveTimeout, PermitWithoutStream: true}),
	}
	switch scheme {
	case "http":
		if caFile != "" {
			return nil, fmt.Errorf("membertunnel: home.ca_file needs an https home.url")
		}
		return append(options, grpc.WithTransportCredentials(insecure.NewCredentials())), nil
	case "https":
	default:
		return nil, fmt.Errorf("membertunnel: home.url scheme %q must be https or http", scheme)
	}
	cfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	if caFile == "" {
		// Authentication is the channel-bound enrollment proof, not the
		// certificate chain (see above).
		cfg.InsecureSkipVerify = true
	} else {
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
	return append(options, grpc.WithTransportCredentials(credentials.NewTLS(cfg))), nil
}
