package membertunnel

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// Both sides derive the same key from the token and both nonces; another
// nonce gives another key, and the key is not the token.
func TestDelegationKeyIsDerivedPerConnection(t *testing.T) {
	memberNonce, homeNonce := newNonce(), newNonce()
	key, err := deriveDelegationKey("secret", memberNonce, homeNonce, "home-1", "member-1")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := deriveDelegationKey("secret", memberNonce, homeNonce, "home-1", "member-1")
	if key != again || key == "secret" || strings.Contains(key, "secret") {
		t.Fatalf("key=%q again=%q", key, again)
	}
	for name, other := range map[string]func() (string, error){
		"another member nonce": func() (string, error) {
			return deriveDelegationKey("secret", newNonce(), homeNonce, "home-1", "member-1")
		},
		"another home nonce": func() (string, error) {
			return deriveDelegationKey("secret", memberNonce, newNonce(), "home-1", "member-1")
		},
		"another member": func() (string, error) {
			return deriveDelegationKey("secret", memberNonce, homeNonce, "home-1", "member-2")
		},
	} {
		if k, err := other(); err != nil || k == key {
			t.Errorf("%s: key=%q err=%v, want another key", name, k, err)
		}
	}
	if _, err := deriveDelegationKey("secret", nil, homeNonce, "home-1", "member-1"); err == nil {
		t.Error("an empty nonce was accepted")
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

// A Member refuses a Home URL that is not https, before dialing.
func TestClientRefusesPlaintextHomeURL(t *testing.T) {
	cli := NewClient(Config{HomeURL: "http://127.0.0.1:1", HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := cli.Run(ctx); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("Run with an http Home URL = %v", err)
	}
}

// The Home's tunnel listener speaks only TLS, and a Member verifies the
// Home's certificate.
func TestTunnelIsTLSOnly(t *testing.T) {
	srv, addr, _ := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	stream, err := agentpb.NewMemberTunnelServiceClient(conn).Connect(ctx)
	if err == nil {
		_ = stream.Send(&agentpb.MemberMessage{Payload: &agentpb.MemberMessage_Enroll{Enroll: &agentpb.MemberEnrollment{HomeId: "home-1", MemberId: "member-1", Token: "secret", Nonce: newNonce()}}})
		_, err = stream.Recv()
	}
	if err == nil {
		t.Fatal("a plaintext connection reached the tunnel")
	}

	// Without the CA file the self-signed Home certificate is not trusted.
	cli := NewClient(Config{HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, nil)
	if err := enrollOnce(ctx, t, cli, addr, ""); err == nil {
		t.Fatal("an untrusted Home certificate was accepted")
	}
	if _, ok := srv.Client("member-1"); ok {
		t.Fatal("a Member enrolled without TLS")
	}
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
