package membertunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/testutil"
)

// startTestServer starts a Home tunnel server on a loopback TLS listener
// with a fresh self-signed certificate. It returns the server, its address
// and the CA file a Member trusts it with.
func startTestServer(t *testing.T, cfg ServerConfig) (*Server, string, string) {
	t.Helper()
	return startTestServerWithKeepalive(t, cfg, keepaliveTime, keepaliveTimeout)
}

func startTestServerWithKeepalive(t *testing.T, cfg ServerConfig, pingEvery, pingTimeout time.Duration) (*Server, string, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(cfg)
	certFile, keyFile := testutil.TLSCert(t)
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	serveTunnel(t, lis, srv, serverOptions(&certificate, pingEvery, pingTimeout))
	return srv, lis.Addr().String(), certFile
}

// startPlaintextTestServer starts a Home tunnel server on a loopback
// plaintext listener, as home.allow_insecure_tunnel does.
func startPlaintextTestServer(t *testing.T, cfg ServerConfig) (*Server, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(cfg)
	serveTunnel(t, lis, srv, InsecureServerOptions())
	return srv, lis.Addr().String()
}

func serveTunnel(t *testing.T, lis net.Listener, srv *Server, options []grpc.ServerOption) {
	t.Helper()
	grpcServer := grpc.NewServer(options...)
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)
}

// enrollOnce dials the Home at addr once over https, as Run does, and
// serves the connection until it ends. ca is home.ca_file; empty means no
// chain verification.
func enrollOnce(ctx context.Context, t *testing.T, cli *Client, addr, ca string) error {
	t.Helper()
	return dialOnce(ctx, t, cli, "https", addr, ca)
}

// dialOnce is enrollOnce for a home.url scheme.
func dialOnce(ctx context.Context, t *testing.T, cli *Client, scheme, addr, ca string) error {
	t.Helper()
	options, err := clientDialOptions(scheme, "127.0.0.1", ca)
	if err != nil {
		t.Fatal(err)
	}
	cli.scheme = scheme
	return cli.connectAndServe(ctx, addr, options)
}

func waitUntilTunnel(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// TestTunnelEndToEndDeleteProject proves the full round trip: Member enrolls,
// Home's RemoteMemberClient (via Server.Client) sends a real RPC over a
// real loopback gRPC connection, the Member dispatches it to a local
// memberclient.Client, and the response decodes correctly back on the Home
// side.
func TestTunnelEndToEndDeleteProject(t *testing.T) {
	states := make(chan bool, 2)
	srv, addr, ca := startTestServer(t, ServerConfig{
		HomeID: "home-1",
		Tokens: map[string]string{"member-1": "secret"},
		OnConnectionChanged: func(_ context.Context, homeID, memberID string, connected bool) error {
			if homeID != "home-1" || memberID != "member-1" {
				t.Errorf("connection callback identity = %q/%q", homeID, memberID)
			}
			states <- connected
			return nil
		},
	})

	var deleted project.ProjectRef
	member := &fakeMember{
		deleteProjectFn: func(_ context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
			deleted = ref
			return nil
		},
	}
	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, member, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cli.Run(ctx) }()

	var mc memberclient.Client
	if !waitUntilTunnel(2*time.Second, func() bool {
		var ok bool
		mc, ok = srv.Client("member-1")
		return ok
	}) {
		t.Fatal("member never enrolled")
	}

	ref := project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "proj-1"}
	if err := mc.DeleteProject(ctx, memberclient.AuthContext{}, ref); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if deleted != ref {
		t.Fatalf("Member deleted %+v, want %+v", deleted, ref)
	}
	if connected := <-states; !connected {
		t.Fatal("first lifecycle callback was not connected")
	}
	cancel()
	select {
	case connected := <-states:
		if connected {
			t.Fatal("disconnect lifecycle callback reported connected")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disconnect lifecycle callback was not called")
	}
}

func TestTunnelEndToEndProjectHTTPStream(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	projectMember := &fakeProjectClient{streamFn: func(_ context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
		if auth.ActorID != "user-1" || ref.ProjectID != "project-1" || req.URL.Path != "/projects/project-1/notebooks/demo/proxy/api" {
			t.Fatalf("auth=%+v ref=%+v path=%q", auth, ref, req.URL.Path)
		}
		if strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return err
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			_ = rw.Flush()
			payload := make([]byte, 4)
			if _, err := io.ReadFull(conn, payload); err != nil {
				return err
			}
			_, err = conn.Write(payload)
			return err
		}
		w.Header().Set("X-Member", "member-1")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(strings.Repeat("streamed-", 10000)))
		return nil
	}}
	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, projectMember)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cli.Run(ctx) }()

	var remote projectclient.StreamClient
	if !waitUntilTunnel(2*time.Second, func() bool {
		candidate, ok := srv.Client("member-1")
		if !ok {
			return false
		}
		remote, ok = candidate.(projectclient.StreamClient)
		return ok
	}) {
		t.Fatal("HTTP stream client never became available")
	}
	req := httptest.NewRequest(http.MethodGet, "/projects/project-1/notebooks/demo/proxy/api", nil)
	rec := httptest.NewRecorder()
	err := remote.ServeProjectHTTP(ctx, memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleViewer}, project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "project-1"}, rec, req)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusCreated || rec.Header().Get("X-Member") != "member-1" || rec.Body.Len() != len("streamed-")*10000 {
		t.Fatalf("status=%d header=%q bytes=%d", rec.Code, rec.Header().Get("X-Member"), rec.Body.Len())
	}

	homeListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	homeHTTP := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_ = remote.ServeProjectHTTP(req.Context(), memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleViewer}, project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "project-1"}, w, req)
	})}
	go func() { _ = homeHTTP.Serve(homeListener) }()
	t.Cleanup(func() { _ = homeHTTP.Close() })
	browser, err := net.Dial("tcp", homeListener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer browser.Close()
	_, _ = io.WriteString(browser, "GET /projects/project-1/notebooks/demo/proxy/api HTTP/1.1\r\nHost: home\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	reader := bufio.NewReader(browser)
	var handshake strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		handshake.WriteString(line)
		if line == "\r\n" {
			break
		}
	}
	if !strings.Contains(handshake.String(), "101 Switching Protocols") {
		t.Fatalf("handshake=%q", handshake.String())
	}
	_, _ = browser.Write([]byte("ping"))
	echo := make([]byte, 4)
	if _, err := io.ReadFull(reader, echo); err != nil {
		t.Fatal(err)
	}
	if string(echo) != "ping" {
		t.Fatalf("websocket echo=%q", echo)
	}
}

// TestTunnelRejectsBadToken proves enrollment fails closed: a Member
// presenting the wrong token never gets registered.
func TestTunnelRejectsBadToken(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})

	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "wrong"}, &fakeMember{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := enrollOnce(ctx, t, cli, addr, ca); err == nil {
		t.Fatal("expected enrollment to be rejected")
	}
	if _, ok := srv.Client("member-1"); ok {
		t.Fatal("member should not be registered after rejected enrollment")
	}
}

// TestTunnelRejectsWrongHomeID proves a Member enrolling against the wrong
// Home identity is rejected, not silently accepted.
func TestTunnelRejectsWrongHomeID(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})

	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-2", MemberID: "member-1", Token: "secret"}, &fakeMember{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := enrollOnce(ctx, t, cli, addr, ca); err == nil {
		t.Fatal("expected enrollment to be rejected for mismatched home_id")
	}
	if _, ok := srv.Client("member-1"); ok {
		t.Fatal("member should not be registered after rejected enrollment")
	}
}

// signalWriter is an http.ResponseWriter that reports its first body write.
type signalWriter struct {
	header http.Header
	wrote  chan struct{}
	once   sync.Once
}

func (w *signalWriter) Header() http.Header { return w.header }
func (w *signalWriter) WriteHeader(int)     {}
func (w *signalWriter) Flush()              {}
func (w *signalWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.wrote) })
	return len(p), nil
}

// TestTunnelHTTPStreamEndsTheMemberRequestWithTheHomeRequest: a long-lived
// response (an event stream) is streamed to the Home as it is written, and
// when the Home's request ends the Member's request context ends too, so
// the Member's handler does not outlive its client.
func TestTunnelHTTPStreamEndsTheMemberRequestWithTheHomeRequest(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	memberDone := make(chan struct{})
	projectMember := &fakeProjectClient{streamFn: func(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: first\n\n"))
		w.(http.Flusher).Flush()
		<-req.Context().Done()
		close(memberDone)
		return nil
	}}
	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, projectMember)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cli.Run(ctx) }()
	var remote Transport
	if !waitUntilTunnel(2*time.Second, func() bool {
		var ok bool
		remote, ok = srv.Client("member-1")
		return ok
	}) {
		t.Fatal("member never enrolled")
	}

	requestCtx, endRequest := context.WithCancel(ctx)
	w := &signalWriter{header: make(http.Header), wrote: make(chan struct{})}
	served := make(chan error, 1)
	go func() {
		served <- remote.ServeProjectHTTP(requestCtx, memberclient.AuthContext{Role: security.ProjectRoleViewer}, project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "project-1"}, w, httptest.NewRequest(http.MethodGet, "/projects/project-1/events", nil))
	}()
	select {
	case <-w.wrote:
	case <-time.After(5 * time.Second):
		t.Fatal("the first event never reached the Home: the stream is buffered")
	}
	endRequest()
	select {
	case <-memberDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the Member's request outlived the Home's")
	}
	<-served
}
