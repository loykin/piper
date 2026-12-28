package membertunnel

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
)

// Config configures a Member's outbound tunnel to its Home.
type Config struct {
	// HomeURL is the Home's tunnel address: https, or http to reach a Home
	// whose tunnel listener is plaintext (home.allow_insecure_tunnel).
	HomeURL  string
	HomeID   string
	MemberID string
	// Token is this Member's static enrollment secret, configured on both
	// sides — see server.go's ServerConfig.Tokens and the package doc for
	// why rotation/revocation is deferred. It never crosses the wire.
	Token string
	// Runtime is this Member's runtime.type, which its enrollment names.
	// execplane.App.RunMemberTunnel sets it from the execution plane.
	Runtime string
	// CAFile is a PEM bundle the Home's tunnel certificate chain is
	// verified against (home.ca_file). Empty: the chain is not verified and
	// the Home is authenticated by the channel-bound enrollment proof only
	// (clientDialOptions).
	CAFile string
}

// Client is the gRPC transport of a remote Member: connect → enroll → feed
// every incoming RPC command and HTTP stream to the Member's Endpoint →
// reconnect on disconnect. It verifies nothing itself; each connection's
// Endpoint checks every call's delegation against this Member's identity
// and the delegation key derived at that connection's enrollment. HTTP
// stream frames are constrained to the Member's private project router and
// cannot name or dial an arbitrary target host.
type Client struct {
	cfg            Config
	member         memberclient.Client
	project        projectclient.StreamClient
	reconnectDelay time.Duration
	// scheme is HomeURL's scheme, for the connection-failure hint.
	scheme string
}

// NewClient creates the tunnel transport of Member cfg.MemberID. member
// serves the project lifecycle RPCs and project the project HTTP stream,
// behind each connection's Endpoint.
func NewClient(cfg Config, member memberclient.Client, project projectclient.StreamClient) *Client {
	return &Client{cfg: cfg, member: member, project: project, reconnectDelay: reconnectDelay}
}

// Run connects to Home and serves RPC commands, reconnecting on disconnect.
// Blocks until ctx is cancelled. The transport follows HomeURL's scheme
// (clientDialOptions); a scheme that does not match the Home's listener
// fails each connection attempt with a hint.
func (c *Client) Run(ctx context.Context) error {
	if c.cfg.HomeURL == "" || c.cfg.HomeID == "" || c.cfg.MemberID == "" {
		return fmt.Errorf("membertunnel client: HomeURL, HomeID, and MemberID are required")
	}
	u, err := url.Parse(c.cfg.HomeURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("membertunnel client: HomeURL %q must be an https or http URL", c.cfg.HomeURL)
	}
	dialOptions, err := clientDialOptions(u.Scheme, u.Hostname(), c.cfg.CAFile)
	if err != nil {
		return err
	}
	c.scheme = u.Scheme
	for {
		if err := c.connectAndServe(ctx, u.Host, dialOptions); err != nil && ctx.Err() == nil {
			slog.Warn("member tunnel disconnected, reconnecting", "member_id", c.cfg.MemberID, "in", c.reconnectDelay, "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(c.reconnectDelay):
		}
	}
}

func (c *Client) connectAndServe(ctx context.Context, target string, dialOptions []grpc.DialOption) error {
	conn, err := grpc.NewClient(target, dialOptions...)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	stub := agentpb.NewMemberTunnelServiceClient(conn)
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := stub.Connect(streamCtx)
	if err != nil {
		return c.transportHint(err)
	}
	return c.transportHint(c.serve(streamCtx, stream))
}

// transportHint adds to a connection failure what a home.url scheme that
// does not match the Home's tunnel listener looks like.
func (c *Client) transportHint(err error) error {
	if status.Code(err) != codes.Unavailable {
		return err
	}
	switch c.scheme {
	case "http":
		return fmt.Errorf("%w (home.url is http, which reaches only a plaintext tunnel, home.allow_insecure_tunnel on the Home; a Home's tunnel serves TLS by default: use https)", err)
	case "https":
		return fmt.Errorf("%w (home.url is https: the Home's tunnel, or a proxy in front of it, must serve TLS; a Home with home.allow_insecure_tunnel and no TLS proxy in front needs http)", err)
	}
	return err
}

// memberStream is the subset of agentpb.MemberTunnelService_ConnectClient
// that serve's frame loop needs, so tests can inject a fake instead of
// requiring a real network listener.
type memberStream interface {
	Context() context.Context
	Send(*agentpb.MemberMessage) error
	Recv() (*agentpb.HomeMessage, error)
}

// memberConn is one enrolled connection on the Member side: its Endpoint,
// keyed with the connection's delegation key, and its open HTTP streams.
type memberConn struct {
	endpoint *Endpoint
	send     func(*agentpb.MemberMessage) error

	mu      sync.Mutex
	streams map[string]*tunnelStream
}

// serve runs the enrollment handshake and the command dispatch loop against
// an already-established stream. It serves no frame from the Home before
// enroll has verified the Home's proof.
func (c *Client) serve(ctx context.Context, stream memberStream) error {
	var sendMu sync.Mutex
	send := func(msg *agentpb.MemberMessage) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return stream.Send(msg)
	}

	key, err := c.enroll(stream, send)
	if err != nil {
		return err
	}
	conn := &memberConn{
		endpoint: NewEndpoint(c.cfg.HomeID, c.cfg.MemberID, key, c.member, c.project),
		send:     send,
		streams:  make(map[string]*tunnelStream),
	}
	defer conn.closeAll()
	slog.Info("member tunnel enrolled", "member_id", c.cfg.MemberID, "home_url", c.cfg.HomeURL)

	for {
		msg, err := stream.Recv()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if open := msg.GetHttpOpen(); open != nil {
			conn.handleHTTPOpen(ctx, open)
			continue
		}
		if frame := msg.GetHttpStream(); frame != nil {
			conn.deliverHTTP(frame)
			continue
		}
		cmd := msg.GetRpcCmd()
		if cmd == nil {
			continue
		}
		// Run off the recv loop so a slow handler can't block other
		// in-flight commands sharing this tunnel.
		go func(cmd *agentpb.MemberRPCCommand) {
			resp := conn.handle(ctx, cmd)
			if err := send(&agentpb.MemberMessage{
				Payload: &agentpb.MemberMessage_Response{Response: resp},
			}); err != nil {
				slog.Warn("member tunnel: send rpc response failed", "method", cmd.Method, "err", err)
			}
		}(cmd)
	}
}

// closeAll fails every open stream once the connection ends.
func (m *memberConn) closeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, stream := range m.streams {
		stream.close(memberclient.ErrMemberUnavailable)
		delete(m.streams, id)
	}
}

func (m *memberConn) handleHTTPOpen(ctx context.Context, open *agentpb.MemberHTTPStreamOpen) {
	sendFrame := func(frame *agentpb.MemberHTTPStreamData) error {
		return m.send(&agentpb.MemberMessage{Payload: &agentpb.MemberMessage_HttpStream{HttpStream: frame}})
	}
	// The request's context ends when the Home ends the stream (its End
	// frame, sent once it is done with the response or its client went
	// away), so a long-lived response such as an event stream stops too.
	streamCtx, cancelStream := context.WithCancel(ctx)
	handler, err := m.endpoint.OpenHTTP(streamCtx, open.Payload)
	if err != nil {
		cancelStream()
		_ = sendFrame(&agentpb.MemberHTTPStreamData{StreamId: open.StreamId, End: true, Error: err.Error()})
		return
	}
	stream := newTunnelStream()
	m.mu.Lock()
	m.streams[open.StreamId] = stream
	m.mu.Unlock()
	reader, inbound := io.Pipe()
	conn := &streamConn{ctx: streamCtx, reader: reader, window: stream.out, send: func(data []byte, end bool) error {
		return sendFrame(&agentpb.MemberHTTPStreamData{StreamId: open.StreamId, Data: data, End: end})
	}}
	go func() {
		defer func() {
			m.mu.Lock()
			if m.streams[open.StreamId] == stream {
				delete(m.streams, open.StreamId)
			}
			m.mu.Unlock()
			cancelStream()
			stream.out.close()
		}()
		pumpFrames(ctx, stream.in, inbound, func(n int) { _ = sendFrame(windowUpdate(open.StreamId, n)) })
	}()
	go func() {
		_ = serveOneHTTP(conn, handler)
		_ = conn.Close()
	}()
}

// deliverHTTP hands one frame from the recv loop to its stream. It never
// blocks.
func (m *memberConn) deliverHTTP(frame *agentpb.MemberHTTPStreamData) {
	m.mu.Lock()
	stream := m.streams[frame.StreamId]
	m.mu.Unlock()
	if stream != nil {
		stream.deliver(frame)
	}
}

func (m *memberConn) handle(ctx context.Context, cmd *agentpb.MemberRPCCommand) *agentpb.MemberRPCResponse {
	resp := &agentpb.MemberRPCResponse{RequestId: cmd.RequestId}
	payload, err := m.endpoint.Call(ctx, cmd.Method, cmd.Payload)
	if err != nil {
		resp.Error = memberclient.EncodeRPCError(err)
		return resp
	}
	resp.Payload = payload
	return resp
}

// enroll runs the Member's side of enrollment (Server.Connect) and returns
// the connection's delegation key. The Member follows the channel binding
// the Home names: the Home verifies the Member's proof against its own
// listener's binding, so a binding changed on the way only fails the
// enrollment. The Member proves the token first and then verifies the
// Home's proof in constant time; a Home that cannot prove the token gets
// nothing but the Member's proof.
func (c *Client) enroll(stream memberStream, send func(*agentpb.MemberMessage) error) (string, error) {
	transcript := enrollment{homeID: c.cfg.HomeID, memberID: c.cfg.MemberID, memberNonce: newNonce()}
	if err := send(&agentpb.MemberMessage{Payload: &agentpb.MemberMessage_Enroll{Enroll: &agentpb.MemberEnrollment{
		HomeId:   transcript.homeID,
		MemberId: transcript.memberID,
		Nonce:    transcript.memberNonce,
		Runtime:  c.cfg.Runtime,
	}}}); err != nil {
		return "", err
	}
	first, err := stream.Recv()
	if err != nil {
		return "", err
	}
	challenge := first.GetChallenge()
	if challenge == nil {
		return "", fmt.Errorf("membertunnel client: Home's first frame is not an enrollment challenge")
	}
	transcript.homeNonce = challenge.Nonce
	transcript.binding = challenge.ChannelBinding
	exporter, isTLS, err := tlsExporter(stream.Context())
	if err != nil {
		return "", err
	}
	switch transcript.binding {
	case agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_TLS_EXPORTER:
		if !isTLS {
			return "", fmt.Errorf("membertunnel client: the Home binds enrollment to TLS but this connection is plaintext")
		}
		transcript.exporter = exporter
	case agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_NONE:
		if isTLS && c.cfg.CAFile == "" {
			slog.Warn("member tunnel: the Home's tunnel is plaintext behind a TLS-terminating proxy (home.allow_insecure_tunnel), and without home.ca_file the proxy is not authenticated: an on-path attacker could relay this connection", "home_url", c.cfg.HomeURL)
		}
	}
	secrets, err := transcript.derive(c.cfg.Token)
	if err != nil {
		return "", err
	}
	if err := send(&agentpb.MemberMessage{Payload: &agentpb.MemberMessage_Proof{Proof: &agentpb.MemberEnrollmentProof{Proof: secrets.memberProof}}}); err != nil {
		return "", err
	}
	second, err := stream.Recv()
	if err != nil {
		return "", err
	}
	accepted := second.GetEnrolled()
	if accepted == nil {
		return "", fmt.Errorf("membertunnel client: Home's enrollment answer is not an acceptance")
	}
	if !proofMatches(secrets.homeProof, accepted.Proof) {
		return "", fmt.Errorf("membertunnel client: the Home failed to prove the enrollment token (a wrong token, or a party between the Member and the Home)")
	}
	return secrets.delegationKey, nil
}
