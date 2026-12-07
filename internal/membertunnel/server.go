package membertunnel

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/loykin/piper/internal/agentpb"
)

// ServerConfig configures the Home-side tunnel server.
type ServerConfig struct {
	HomeID string
	// Tokens maps MemberID to its static enrollment secret, one per Member
	// — see the package doc for why rotation/revocation isn't built yet.
	// A token is the secret of the enrollment proofs and of each
	// connection's delegation key; it never crosses the wire and never keys
	// a signature itself.
	Tokens map[string]string
	// OnConnectionChanged persists Home-owned lifecycle state. It is invoked
	// only for an accepted connection; a refused second enrollment changes
	// nothing.
	OnConnectionChanged func(ctx context.Context, homeID, memberID string, connected bool) error
}

// Server is the Home-side MemberTunnelService implementation: it accepts
// enrollment from remote Members and exposes a Transport per enrolled
// Member via Client.
type Server struct {
	agentpb.UnimplementedMemberTunnelServiceServer
	cfg ServerConfig

	mu      sync.RWMutex
	members map[string]*remoteMemberClient // memberID → active connection
}

// NewServer creates a Home-side tunnel server. Register it with
// agentpb.RegisterMemberTunnelServiceServer(grpcServer, srv).
func NewServer(cfg ServerConfig) *Server {
	return &Server{cfg: cfg, members: make(map[string]*remoteMemberClient)}
}

// Client returns the transport of an enrolled, currently connected Member.
func (s *Server) Client(memberID string) (Transport, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.members[memberID]
	if !ok {
		return nil, false
	}
	return c, true
}

// Connect implements agentpb.MemberTunnelServiceServer. Enrollment is a
// mutual proof of the member's token bound to this connection
// (enrollment.derive; docs/design/federation.md#trust-model):
//
//  1. The Member's MemberEnrollment names this Home and a member id and
//     carries its nonce.
//  2. The Home answers MemberEnrollmentChallenge with its nonce and the
//     channel binding of its listener: the TLS exporter, or none on a
//     plaintext listener (home.allow_insecure_tunnel).
//  3. The Member's MemberEnrollmentProof must match the proof derived from
//     cfg.Tokens[member_id] (compared in constant time); an unknown member
//     id fails the same way.
//  4. Only then is the connection registered, provided the member id has
//     no live connection (a second enrollment is refused with
//     AlreadyExists, not a takeover), and answered, before any other
//     frame, with MemberEnrollmentAccepted carrying the Home's proof.
//
// The Home reveals its proof only to a peer that has proven the token.
// Every later frame must be a MemberRPCResponse or a project HTTP stream
// frame.
func (s *Server) Connect(stream agentpb.MemberTunnelService_ConnectServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	enroll := first.GetEnroll()
	if enroll == nil {
		return status.Error(codes.InvalidArgument, "membertunnel: first frame must be MemberEnrollment")
	}
	if enroll.HomeId != s.cfg.HomeID {
		return status.Errorf(codes.PermissionDenied, "membertunnel: home_id %q does not match this Home", enroll.HomeId)
	}
	transcript := enrollment{
		homeID:      s.cfg.HomeID,
		memberID:    enroll.MemberId,
		memberNonce: enroll.Nonce,
		homeNonce:   newNonce(),
		binding:     agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_NONE,
	}
	exporter, isTLS, err := tlsExporter(stream.Context())
	if err != nil {
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	if isTLS {
		transcript.binding = agentpb.MemberChannelBinding_MEMBER_CHANNEL_BINDING_TLS_EXPORTER
		transcript.exporter = exporter
	}
	if len(transcript.memberNonce) != nonceSize {
		return status.Errorf(codes.InvalidArgument, "membertunnel: enrollment nonce must be %d bytes", nonceSize)
	}
	if err := stream.Send(&agentpb.HomeMessage{Payload: &agentpb.HomeMessage_Challenge{Challenge: &agentpb.MemberEnrollmentChallenge{
		Nonce:          transcript.homeNonce,
		ChannelBinding: transcript.binding,
	}}}); err != nil {
		return err
	}
	second, err := stream.Recv()
	if err != nil {
		return err
	}
	proof := second.GetProof()
	if proof == nil {
		return status.Error(codes.InvalidArgument, "membertunnel: second frame must be MemberEnrollmentProof")
	}
	token := s.cfg.Tokens[enroll.MemberId]
	secrets, err := transcript.derive(token)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	if token == "" || !proofMatches(secrets.memberProof, proof.Proof) {
		return status.Errorf(codes.PermissionDenied, "membertunnel: member %q failed enrollment", enroll.MemberId)
	}

	var sendMu sync.Mutex
	send := func(msg *agentpb.HomeMessage) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return stream.Send(msg)
	}
	rc := newRemoteMemberClient(enroll.MemberId, secrets.delegationKey, send)

	// Register and answer under sendMu, so the acceptance is the first
	// frame the Member sees even if a caller finds rc at once.
	sendMu.Lock()
	s.mu.Lock()
	if _, live := s.members[enroll.MemberId]; live {
		s.mu.Unlock()
		sendMu.Unlock()
		return status.Errorf(codes.AlreadyExists, "membertunnel: member %q already has a live connection", enroll.MemberId)
	}
	s.members[enroll.MemberId] = rc
	s.mu.Unlock()
	err = stream.Send(&agentpb.HomeMessage{Payload: &agentpb.HomeMessage_Enrolled{Enrolled: &agentpb.MemberEnrollmentAccepted{Proof: secrets.homeProof}}})
	sendMu.Unlock()
	if err != nil {
		s.remove(enroll.MemberId)
		rc.closeAll()
		return err
	}
	if s.cfg.OnConnectionChanged != nil {
		if err := s.cfg.OnConnectionChanged(stream.Context(), enroll.HomeId, enroll.MemberId, true); err != nil {
			s.remove(enroll.MemberId)
			rc.closeAll()
			return status.Errorf(codes.Internal, "membertunnel: persist enrollment: %v", err)
		}
	}
	slog.Info("member enrolled", "member_id", enroll.MemberId, "home_id", enroll.HomeId, "channel_binding", transcript.binding.String())
	defer func() {
		s.remove(enroll.MemberId)
		rc.closeAll()
		if s.cfg.OnConnectionChanged != nil {
			disconnectCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.cfg.OnConnectionChanged(disconnectCtx, enroll.HomeId, enroll.MemberId, false); err != nil {
				slog.Error("persist member disconnect failed", "member_id", enroll.MemberId, "err", err)
			}
		}
		slog.Info("member disconnected", "member_id", enroll.MemberId)
	}()

	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		resp := msg.GetResponse()
		if frame := msg.GetHttpStream(); frame != nil {
			rc.deliverHTTP(frame)
			continue
		}
		if resp == nil {
			return fmt.Errorf("membertunnel: member %q sent an unexpected frame after enrollment", enroll.MemberId)
		}
		rc.deliver(resp)
	}
}

// remove drops memberID's connection. Only the connection that registered
// it calls this: a second enrollment never replaces a live one.
func (s *Server) remove(memberID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.members, memberID)
}

var _ agentpb.MemberTunnelServiceServer = (*Server)(nil)
