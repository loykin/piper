package membertunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/testutil"
)

// testDelegationKey is a connection's delegation key from token, as an
// enrollment over TLS derives it.
func testDelegationKey(t *testing.T, token string) string {
	t.Helper()
	secrets, err := testTranscript().derive(token)
	if err != nil {
		t.Fatal(err)
	}
	return secrets.delegationKey
}

func testTranscript() enrollment {
	return enrollment{
		homeID: "home-1", memberID: "member-1",
		memberNonce: newNonce(), homeNonce: newNonce(),
		binding:  agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_TLS_EXPORTER,
		exporter: newNonce(),
	}
}

// Both sides derive the same proofs and key from the same transcript and
// token; any other transcript field or token gives others. None of them is
// the token, and the two proofs and the key differ.
func TestEnrollmentSecretsAreBoundToTheTranscript(t *testing.T) {
	base := testTranscript()
	secrets, err := base.derive("secret")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := base.derive("secret")
	if !bytes.Equal(secrets.memberProof, again.memberProof) || !bytes.Equal(secrets.homeProof, again.homeProof) || secrets.delegationKey != again.delegationKey {
		t.Fatal("the same transcript derived different secrets")
	}
	if bytes.Equal(secrets.memberProof, secrets.homeProof) || strings.Contains(secrets.delegationKey, "secret") || bytes.Contains(secrets.memberProof, []byte("secret")) {
		t.Fatalf("secrets = %+v", secrets)
	}
	variants := map[string]func(e *enrollment) string{
		"another token":        func(*enrollment) string { return "other" },
		"another member nonce": func(e *enrollment) string { e.memberNonce = newNonce(); return "secret" },
		"another home nonce":   func(e *enrollment) string { e.homeNonce = newNonce(); return "secret" },
		"another member":       func(e *enrollment) string { e.memberID = "member-2"; return "secret" },
		"another home":         func(e *enrollment) string { e.homeID = "home-2"; return "secret" },
		"another TLS session":  func(e *enrollment) string { e.exporter = newNonce(); return "secret" },
		"no channel binding": func(e *enrollment) string {
			e.binding, e.exporter = agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_NONE, nil
			return "secret"
		},
	}
	for name, change := range variants {
		e := base
		token := change(&e)
		other, err := e.derive(token)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if bytes.Equal(other.memberProof, secrets.memberProof) || bytes.Equal(other.homeProof, secrets.homeProof) || other.delegationKey == secrets.delegationKey {
			t.Errorf("%s: derived the same secrets", name)
		}
	}
	for name, change := range map[string]func(e *enrollment){
		"short nonce":               func(e *enrollment) { e.memberNonce = e.memberNonce[:8] },
		"TLS binding, no exporter":  func(e *enrollment) { e.exporter = nil },
		"no binding, with exporter": func(e *enrollment) { e.binding = agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_NONE },
		"unspecified binding":       func(e *enrollment) { e.binding = agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_UNSPECIFIED },
	} {
		e := base
		change(&e)
		if _, err := e.derive("secret"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// NewToken returns 32 random bytes, base64url: 43 characters, at least
// MinTokenBytes long, and a fresh one each time.
func TestNewToken(t *testing.T) {
	token := NewToken()
	if len(token) != 43 || len(token) < MinTokenBytes || strings.ContainsAny(token, "+/=") || token == NewToken() {
		t.Fatalf("token = %q", token)
	}
}

// The endpoint forgets a nonce once its delegation has expired, so the
// replay set stays bounded by the delegations of one lifetime.
func TestEndpointPrunesExpiredNonces(t *testing.T) {
	e := NewEndpoint("home-1", "member-1", "key", &fakeMember{}, nil)
	e.seen["old"] = time.Now().Add(-time.Second)
	e.seen["live"] = time.Now().Add(time.Minute)
	ref := project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "p"}
	raw, _ := json.Marshal(struct{}{})
	auth, err := memberclient.SignDelegation(memberclient.AuthContext{Role: security.ProjectRoleAdmin}, ref, MethodDeleteProject, raw, "key", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := encodeCall(auth, ref, struct{}{})
	if _, err := e.Call(context.Background(), MethodDeleteProject, payload); err != nil {
		t.Fatal(err)
	}
	if _, kept := e.seen["old"]; kept || len(e.seen) != 2 {
		t.Fatalf("seen = %v, want the live nonce and the new one", e.seen)
	}
}

// deleteOver enrolls cli in the background and makes one call over the
// enrolled connection, which proves the delegation keys of both sides
// agree.
func deleteOver(t *testing.T, srv *Server, cli *Client) {
	t.Helper()
	deleted := make(chan struct{}, 1)
	cli.member = &fakeMember{deleteProjectFn: func(context.Context, memberclient.AuthContext, project.ProjectRef) error {
		deleted <- struct{}{}
		return nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = cli.Run(ctx) }()
	var remote Transport
	if !waitUntilTunnel(5*time.Second, func() bool {
		var ok bool
		remote, ok = srv.Client("member-1")
		return ok
	}) {
		t.Fatal("member never enrolled")
	}
	ref := project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "p"}
	if err := remote.DeleteProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, ref); err != nil {
		t.Fatalf("call over the enrolled connection: %v", err)
	}
	<-deleted
}

// Zero config: the Home serves its generated certificate (no server.tls),
// the Member sets no home.ca_file, and enrollment over TLS still succeeds,
// authenticated by the channel-bound proofs.
func TestZeroConfigTLSEnrollment(t *testing.T) {
	certificate, created, err := LoadOrCreateCertificate(t.TempDir())
	if err != nil || !created {
		t.Fatalf("LoadOrCreateCertificate: created=%v err=%v", created, err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	serveTunnel(t, lis, srv, ServerOptions(certificate))
	deleteOver(t, srv, NewClient(Config{HomeURL: "https://" + lis.Addr().String(), HomeID: "home-1", MemberID: "member-1", Token: "secret"}, nil, nil))
}

// With home.ca_file the Member verifies the chain as well: the CA that
// signed the Home's certificate enrolls, another CA is refused before
// enrollment.
func TestCAFileVerifiesTheHomeCertificate(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	otherCA, _ := testutil.TLSCert(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cli := NewClient(Config{HomeID: "home-1", MemberID: "member-1", Token: "secret", CAFile: otherCA}, &fakeMember{}, nil)
	if err := enrollOnce(ctx, t, cli, addr, otherCA); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("a Home certificate from another CA: %v", err)
	}
	if _, ok := srv.Client("member-1"); ok {
		t.Fatal("a Member enrolled against an untrusted certificate")
	}
	deleteOver(t, srv, NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, nil, nil))
}

// home.allow_insecure_tunnel: a plaintext listener and an http home.url
// enroll with no channel binding; the token still never crosses the wire.
func TestPlaintextTunnelEnrolls(t *testing.T) {
	srv, addr := startPlaintextTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	deleteOver(t, srv, NewClient(Config{HomeURL: "http://" + addr, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, nil, nil))
}

// A plaintext Home behind a TLS-terminating proxy (an ingress): the Member
// dials https, the Home names no channel binding, and the Member follows.
func TestPlaintextHomeBehindATLSTerminatingProxyEnrolls(t *testing.T) {
	srv, addr := startPlaintextTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	proxy := startTLSTerminatingProxy(t, addr)
	deleteOver(t, srv, NewClient(Config{HomeURL: "https://" + proxy, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, nil, nil))
}

// A home.url scheme that does not match the Home's listener fails at
// connect, with a hint that names the setting.
func TestMismatchedSchemeFailsClearly(t *testing.T) {
	tlsHome, tlsAddr, _ := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	plainHome, plainAddr := startPlaintextTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	for _, tc := range []struct {
		name, scheme, addr, want string
		home                     *Server
	}{
		{"http Member, TLS Home", "http", tlsAddr, "home.url is http", tlsHome},
		{"https Member, plaintext Home", "https", plainAddr, "home.url is https", plainHome},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cli := NewClient(Config{HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, nil)
		err := dialOnce(ctx, t, cli, tc.scheme, tc.addr, "")
		cancel()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error naming %q", tc.name, err, tc.want)
		}
		t.Logf("%s: %v", tc.name, err)
		if _, ok := tc.home.Client("member-1"); ok {
			t.Errorf("%s: the Member enrolled", tc.name)
		}
	}
}

// fakeHome is a tunnel server that knows the wrong token: it answers the
// Member's proof with its own (wrong) proof and then sends a command.
type fakeHome struct {
	agentpb.UnimplementedMemberTunnelServiceServer
	token string
}

func (f *fakeHome) Connect(stream agentpb.MemberTunnelService_ConnectServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	exporter, _, err := tlsExporter(stream.Context())
	if err != nil {
		return err
	}
	e := enrollment{homeID: "home-1", memberID: first.GetEnroll().MemberId, memberNonce: first.GetEnroll().Nonce, homeNonce: newNonce(), binding: agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_TLS_EXPORTER, exporter: exporter}
	if err := stream.Send(&agentpb.HomeMessage{Payload: &agentpb.HomeMessage_Challenge{Challenge: &agentpb.MemberEnrollmentChallenge{Nonce: e.homeNonce, ChannelBinding: e.binding}}}); err != nil {
		return err
	}
	if _, err := stream.Recv(); err != nil {
		return err
	}
	secrets, err := e.derive(f.token)
	if err != nil {
		return err
	}
	_ = stream.Send(&agentpb.HomeMessage{Payload: &agentpb.HomeMessage_Enrolled{Enrolled: &agentpb.MemberEnrollmentAccepted{Proof: secrets.homeProof}}})
	_ = stream.Send(&agentpb.HomeMessage{Payload: &agentpb.HomeMessage_RpcCmd{RpcCmd: &agentpb.MemberRPCCommand{RequestId: "1", Method: MethodDeleteProject}}})
	_, err = stream.Recv()
	return err
}

// A wrong token fails in both directions: the Home refuses a Member that
// cannot prove the token, and a Member refuses a Home that cannot, and
// then serves none of its commands.
func TestWrongTokenFailsBothDirections(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cli := NewClient(Config{HomeID: "home-1", MemberID: "member-1", Token: "wrong"}, &fakeMember{}, nil)
	if err := enrollOnce(ctx, t, cli, addr, ca); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("Member with a wrong token: %v, want PermissionDenied", err)
	}
	unknown := NewClient(Config{HomeID: "home-1", MemberID: "member-9", Token: "secret"}, &fakeMember{}, nil)
	if err := enrollOnce(ctx, t, unknown, addr, ca); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unknown member id: %v, want PermissionDenied", err)
	}
	if _, ok := srv.Client("member-1"); ok {
		t.Fatal("a Member with a wrong token enrolled")
	}

	certFile, keyFile := testutil.TLSCert(t)
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(ServerOptions(certificate)...)
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, &fakeHome{token: "wrong"})
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)
	called := false
	member := &fakeMember{deleteProjectFn: func(context.Context, memberclient.AuthContext, project.ProjectRef) error {
		called = true
		return nil
	}}
	victim := NewClient(Config{HomeID: "home-1", MemberID: "member-1", Token: "secret"}, member, nil)
	if err := enrollOnce(ctx, t, victim, lis.Addr().String(), ""); err == nil || !strings.Contains(err.Error(), "failed to prove") {
		t.Fatalf("Home with a wrong token: %v", err)
	}
	if called {
		t.Fatal("the Member served a command from a Home that failed its proof")
	}
}

// relayingMITM terminates the Member's TLS with its own certificate,
// re-dials the Home over TLS and relays every enrollment frame both ways,
// recording them; downgrade also rewrites the Home's channel binding to
// none.
type relayingMITM struct {
	agentpb.UnimplementedMemberTunnelServiceServer
	home      string
	downgrade bool

	mu       sync.Mutex
	recorded [][]byte
}

func (m *relayingMITM) record(msg proto.Message) {
	raw, _ := proto.Marshal(msg)
	m.mu.Lock()
	m.recorded = append(m.recorded, raw)
	m.mu.Unlock()
}

func (m *relayingMITM) Connect(down agentpb.MemberTunnelService_ConnectServer) error {
	conn, err := grpc.NewClient(m.home, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	up, err := agentpb.NewMemberTunnelServiceClient(conn).Connect(down.Context())
	if err != nil {
		return err
	}
	errs := make(chan error, 2)
	go func() {
		for {
			msg, err := down.Recv()
			if err != nil {
				errs <- err
				return
			}
			m.record(msg)
			if err := up.Send(msg); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		for {
			msg, err := up.Recv()
			if err != nil {
				errs <- err
				return
			}
			m.record(msg)
			if challenge := msg.GetChallenge(); challenge != nil && m.downgrade {
				challenge.ChannelBinding = agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_NONE
			}
			if err := down.Send(msg); err != nil {
				errs <- err
				return
			}
		}
	}()
	return <-errs
}

// A party that terminates TLS between a Member without home.ca_file and
// the Home, and relays every frame, cannot enroll the Member: the proofs
// are bound to the TLS exporter, which differs on its two TLS sessions,
// and rewriting the binding to none fails the same way. Nothing it relays
// contains the token.
func TestChannelBindingRejectsATLSTerminatingRelay(t *testing.T) {
	const token = "a-token-the-relay-must-never-see-0123456789"
	for _, downgrade := range []bool{false, true} {
		srv, homeAddr, _ := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": token}})
		mitm := &relayingMITM{home: homeAddr, downgrade: downgrade}
		certFile, keyFile := testutil.TLSCert(t)
		certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			t.Fatal(err)
		}
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		grpcServer := grpc.NewServer(ServerOptions(certificate)...)
		agentpb.RegisterMemberTunnelServiceServer(grpcServer, mitm)
		go func() { _ = grpcServer.Serve(lis) }()
		t.Cleanup(grpcServer.Stop)

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cli := NewClient(Config{HomeID: "home-1", MemberID: "member-1", Token: token}, &fakeMember{}, nil)
		err = enrollOnce(ctx, t, cli, lis.Addr().String(), "")
		cancel()
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("downgrade=%v: enrollment through a TLS-terminating relay: %v, want PermissionDenied", downgrade, err)
		}
		if _, ok := srv.Client("member-1"); ok {
			t.Fatalf("downgrade=%v: the relayed Member enrolled", downgrade)
		}
		mitm.mu.Lock()
		if len(mitm.recorded) < 3 {
			t.Fatalf("downgrade=%v: relayed %d frames, want the enrollment, challenge and proof", downgrade, len(mitm.recorded))
		}
		for _, raw := range mitm.recorded {
			if bytes.Contains(raw, []byte(token)) {
				t.Fatalf("downgrade=%v: the token crossed the wire", downgrade)
			}
		}
		mitm.mu.Unlock()
	}
}

// startTLSTerminatingProxy is an ingress: it terminates TLS (h2) with its
// own certificate and forwards the plaintext bytes to upstream.
func startTLSTerminatingProxy(t *testing.T, upstream string) string {
	t.Helper()
	certFile, keyFile := testutil.TLSCert(t)
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	lis, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	go func() {
		for {
			down, err := lis.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", upstream)
			if err != nil {
				_ = down.Close()
				continue
			}
			go func() { _, _ = io.Copy(up, down); _ = up.Close() }()
			go func() { _, _ = io.Copy(down, up); _ = down.Close() }()
		}
	}()
	return lis.Addr().String()
}

// freezableProxy forwards TCP between a Member and the Home until frozen;
// frozen, it forwards nothing and closes nothing, like a host that vanished.
type freezableProxy struct {
	addr   string
	mu     sync.Mutex
	frozen bool
	stop   chan struct{}
}

func startFreezableProxy(t *testing.T, upstream string) *freezableProxy {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &freezableProxy{addr: lis.Addr().String(), stop: make(chan struct{})}
	var conns []net.Conn
	var connsMu sync.Mutex
	t.Cleanup(func() {
		close(p.stop)
		_ = lis.Close()
		connsMu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		connsMu.Unlock()
	})
	go func() {
		for {
			down, err := lis.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", upstream)
			if err != nil {
				_ = down.Close()
				continue
			}
			connsMu.Lock()
			conns = append(conns, down, up)
			connsMu.Unlock()
			go p.pipe(up, down)
			go p.pipe(down, up)
		}
	}()
	return p
}

func (p *freezableProxy) pipe(dst io.Writer, src io.Reader) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		p.mu.Lock()
		frozen := p.frozen
		p.mu.Unlock()
		if frozen {
			<-p.stop
			return
		}
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *freezableProxy) freeze() {
	p.mu.Lock()
	p.frozen = true
	p.mu.Unlock()
}

// TestSecondEnrollmentIsRefusedUntilTheDeadConnectionIsDropped (G6): a
// second enrollment for a member id with a live connection is refused, not
// a takeover. When the first Member's host vanishes without closing its
// connection, keepalive drops that connection and the restarted Member
// enrolls within about ping interval + ping timeout + reconnect delay.
func TestSecondEnrollmentIsRefusedUntilTheDeadConnectionIsDropped(t *testing.T) {
	const pingEvery, pingTimeout, retry = time.Second, time.Second, 100 * time.Millisecond
	srv, addr, ca := startTestServerWithKeepalive(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}}, pingEvery, pingTimeout)
	proxy := startFreezableProxy(t, addr)
	first := NewClient(Config{HomeURL: "https://" + proxy.addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, nil)
	firstCtx, stopFirst := context.WithCancel(context.Background())
	defer stopFirst()
	go func() { _ = first.Run(firstCtx) }()
	var old Transport
	if !waitUntilTunnel(5*time.Second, func() bool {
		var ok bool
		old, ok = srv.Client("member-1")
		return ok
	}) {
		t.Fatal("first Member never enrolled")
	}

	// The first Member's host vanishes: nothing it sends arrives any more.
	proxy.freeze()
	stopFirst()
	vanished := time.Now()

	deleted := make(chan struct{}, 1)
	restarted := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{deleteProjectFn: func(context.Context, memberclient.AuthContext, project.ProjectRef) error {
		deleted <- struct{}{}
		return nil
	}}, nil)
	restarted.reconnectDelay = retry
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attemptCtx, attemptCancel := context.WithTimeout(ctx, time.Second)
	err := enrollOnce(attemptCtx, t, restarted, addr, ca)
	attemptCancel()
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("second enrollment while the first is live: %v, want AlreadyExists", err)
	}
	if current, _ := srv.Client("member-1"); current != old {
		t.Fatal("a refused enrollment replaced the live connection")
	}

	go func() { _ = restarted.Run(ctx) }()
	bound := pingEvery + pingTimeout + retry + 3*time.Second
	var current Transport
	if !waitUntilTunnel(bound, func() bool {
		var ok bool
		current, ok = srv.Client("member-1")
		return ok && current != old
	}) {
		t.Fatalf("the restarted Member was not enrolled within %s of the first one vanishing", bound)
	}
	t.Logf("restarted Member enrolled %s after the first vanished", time.Since(vanished).Round(10*time.Millisecond))
	ref := project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "p"}
	if err := current.DeleteProject(ctx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, ref); err != nil {
		t.Fatalf("call over the new connection: %v", err)
	}
	<-deleted
}
