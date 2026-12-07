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

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
)

// Config configures a Member's outbound tunnel to its Home.
type Config struct {
	// HomeURL is the Home's tunnel address; it must be https.
	HomeURL  string
	HomeID   string
	MemberID string
	// Token is this Member's static enrollment secret, configured on both
	// sides — see server.go's ServerConfig.Tokens and the package doc for
	// why rotation/revocation is deferred.
	Token string
	// CAFile is a PEM bundle the Home's tunnel certificate is verified
	// against (home.ca_file); empty means the system roots.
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
}

// NewClient creates the tunnel transport of Member cfg.MemberID. member
// serves the project lifecycle RPCs and project the project HTTP stream,
// behind each connection's Endpoint.
func NewClient(cfg Config, member memberclient.Client, project projectclient.StreamClient) *Client {
	return &Client{cfg: cfg, member: member, project: project, reconnectDelay: reconnectDelay}
}

// Run connects to Home and serves RPC commands, reconnecting on disconnect.
// Blocks until ctx is cancelled. A HomeURL that is not https fails at once:
// the tunnel carries the enrollment token and is TLS only.
func (c *Client) Run(ctx context.Context) error {
	if c.cfg.HomeURL == "" || c.cfg.HomeID == "" || c.cfg.MemberID == "" {
		return fmt.Errorf("membertunnel client: HomeURL, HomeID, and MemberID are required")
	}
	u, err := url.Parse(c.cfg.HomeURL)
	if err != nil || u.Host == "" || u.Scheme != "https" {
		return fmt.Errorf("membertunnel client: HomeURL %q must be an https URL", c.cfg.HomeURL)
	}
	dialOptions, err := clientDialOptions(u.Hostname(), c.cfg.CAFile)
	if err != nil {
		return err
	}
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
		return err
	}
	return c.serve(streamCtx, stream)
}

// memberStream is the subset of agentpb.MemberTunnelService_ConnectClient
// that serve's frame loop needs, so tests can inject a fake instead of
// requiring a real network listener.
type memberStream interface {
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
// an already-established stream.
func (c *Client) serve(ctx context.Context, stream memberStream) error {
	var sendMu sync.Mutex
	send := func(msg *agentpb.MemberMessage) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return stream.Send(msg)
	}

	memberNonce := newNonce()
	if err := send(&agentpb.MemberMessage{
		Payload: &agentpb.MemberMessage_Enroll{
			Enroll: &agentpb.MemberEnrollment{
				HomeId:   c.cfg.HomeID,
				MemberId: c.cfg.MemberID,
				Token:    c.cfg.Token,
				Nonce:    memberNonce,
			},
		},
	}); err != nil {
		return err
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	accepted := first.GetEnrolled()
	if accepted == nil {
		return fmt.Errorf("membertunnel client: Home's first frame is not an enrollment acceptance")
	}
	key, err := deriveDelegationKey(c.cfg.Token, memberNonce, accepted.Nonce, c.cfg.HomeID, c.cfg.MemberID)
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
