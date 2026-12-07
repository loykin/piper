package membertunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
)

// remoteMemberClient is the Transport of one enrolled Member's connection:
// it sends an RPC per memberclient.Client method over the tunnel and awaits
// the correlated response, and relays project HTTP streams (httpstream.go).
// It signs with the connection's delegation key, derived at enrollment
// (deriveDelegationKey); the key dies with the connection. Returned by
// Server.Client.
type remoteMemberClient struct {
	rpcMethods
	memberID string
	key      string
	send     func(*agentpb.HomeMessage) error

	mu      sync.Mutex
	pending map[string]chan *agentpb.MemberRPCResponse
	streams map[string]*tunnelStream
	closed  bool
}

func newRemoteMemberClient(memberID, key string, send func(*agentpb.HomeMessage) error) *remoteMemberClient {
	r := &remoteMemberClient{
		memberID: memberID,
		key:      key,
		send:     send,
		pending:  make(map[string]chan *agentpb.MemberRPCResponse),
		streams:  make(map[string]*tunnelStream),
	}
	r.rpcMethods = rpcMethods{c: r}
	return r
}

// deliver routes an incoming MemberRPCResponse to the goroutine waiting on
// it. Called from the Connect handler's recv loop (server.go).
func (r *remoteMemberClient) deliver(resp *agentpb.MemberRPCResponse) {
	r.mu.Lock()
	ch := r.pending[resp.RequestId]
	delete(r.pending, resp.RequestId)
	r.mu.Unlock()
	if ch != nil {
		ch <- resp
	}
}

// closeAll unblocks every in-flight call once the tunnel connection ends.
func (r *remoteMemberClient) closeAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for id, ch := range r.pending {
		close(ch)
		delete(r.pending, id)
	}
	for id, stream := range r.streams {
		stream.close(fmt.Errorf("%w: connection to member %q closed", memberclient.ErrMemberUnavailable, r.memberID))
		delete(r.streams, id)
	}
}

// caller carries one signed, encoded call to a Member's Endpoint and returns
// its encoded response. remoteMemberClient (the tunnel) and InProcess (the
// Local Member) are the two implementations; call signs and encodes for
// both, so a local and a remote Member receive the same envelope.
type caller interface {
	signingKey() string
	roundTrip(ctx context.Context, method string, payload []byte) ([]byte, error)
}

func call[Req, Resp any](ctx context.Context, c caller, method string, auth memberclient.AuthContext, ref project.ProjectRef, req Req) (Resp, error) {
	var zero Resp
	requestPayload, err := json.Marshal(req)
	if err != nil {
		return zero, fmt.Errorf("membertunnel: encode request for delegation: %w", err)
	}
	auth, err = memberclient.SignDelegation(auth, ref, method, requestPayload, c.signingKey(), time.Now())
	if err != nil {
		return zero, err
	}
	payload, err := encodeCall(auth, ref, req)
	if err != nil {
		return zero, err
	}
	response, err := c.roundTrip(ctx, method, payload)
	if err != nil {
		return zero, err
	}
	var out Resp
	if len(response) > 0 {
		if err := json.Unmarshal(response, &out); err != nil {
			return zero, fmt.Errorf("membertunnel: decode response: %w", err)
		}
	}
	return out, nil
}

func (r *remoteMemberClient) signingKey() string { return r.key }

// roundTrip sends one RPC command over the tunnel and waits for its
// correlated response.
func (r *remoteMemberClient) roundTrip(ctx context.Context, method string, payload []byte) ([]byte, error) {
	requestID := uuid.NewString()
	ch := make(chan *agentpb.MemberRPCResponse, 1)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, fmt.Errorf("%w: member %q is not connected", memberclient.ErrMemberUnavailable, r.memberID)
	}
	r.pending[requestID] = ch
	r.mu.Unlock()

	cmd := &agentpb.HomeMessage{Payload: &agentpb.HomeMessage_RpcCmd{RpcCmd: &agentpb.MemberRPCCommand{
		RequestId: requestID,
		Method:    method,
		Payload:   payload,
	}}}
	if err := r.send(cmd); err != nil {
		r.mu.Lock()
		delete(r.pending, requestID)
		r.mu.Unlock()
		return nil, fmt.Errorf("%w: send to member %q: %v", memberclient.ErrMemberUnavailable, r.memberID, err)
	}
	defer func() {
		r.mu.Lock()
		if r.pending[requestID] == ch {
			delete(r.pending, requestID)
		}
		r.mu.Unlock()
	}()

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("%w: connection to member %q closed", memberclient.ErrMemberUnavailable, r.memberID)
		}
		if resp.Error != "" {
			return nil, memberclient.DecodeRPCError(resp.Error)
		}
		return resp.Payload, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// rpcMethods implements the typed memberclient.Client methods over a
// caller. Both transports embed it.
type rpcMethods struct{ c caller }

func (r rpcMethods) CreateProject(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
	_, err := call[struct{}, struct{}](ctx, r.c, MethodCreateProject, auth, ref, struct{}{})
	return err
}

func (r rpcMethods) DeleteProject(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
	_, err := call[struct{}, struct{}](ctx, r.c, MethodDeleteProject, auth, ref, struct{}{})
	return err
}

var _ Transport = (*remoteMemberClient)(nil)
