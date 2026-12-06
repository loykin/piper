package membertunnel

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
)

// Endpoint is the Member side of the Member boundary
// (docs/design/control-execution-split.md §1). It verifies every call's
// signed delegation against this Member's identity (home, member) and key,
// and only then hands the call to the Member's own implementation. Both
// transports feed it: the gRPC tunnel Client for a remote Member and
// InProcess for the Local Member. Neither transport verifies anything on
// its own, so a local and a remote Member accept exactly the same calls.
type Endpoint struct {
	homeID   string
	memberID string
	key      string
	member   memberclient.Client
	project  projectclient.Client
}

// NewEndpoint builds the endpoint of Member memberID of Home homeID. key is
// the delegation signing key shared with the Home: the enrollment token for
// a remote Member, a per-process random key for the Local Member. member
// serves the typed run RPCs; project serves the project relay (buffered,
// and streamed when it also implements projectclient.StreamClient).
func NewEndpoint(homeID, memberID, key string, member memberclient.Client, project projectclient.Client) *Endpoint {
	return &Endpoint{homeID: homeID, memberID: memberID, key: key, member: member, project: project}
}

// Call verifies one RPC call (the encoded callEnvelope of method) and
// dispatches it to the Member. The result is the encoded response.
func (e *Endpoint) Call(ctx context.Context, method string, payload []byte) ([]byte, error) {
	if err := verifyCall(payload, e.key, e.homeID, e.memberID, method, time.Now()); err != nil {
		return nil, err
	}
	return dispatch(ctx, e.member, method, payload, e.project)
}

// OpenHTTP verifies the delegation of one project HTTP stream and returns
// the handler that serves the single request it names, under ctx (the
// stream's lifetime). A request whose method, path or query differ from
// the signed ones answers 403, so a delegation for one path cannot be
// replayed against another.
func (e *Endpoint) OpenHTTP(ctx context.Context, payload []byte) (http.Handler, error) {
	if err := verifyCall(payload, e.key, e.homeID, e.memberID, MethodProjectHTTP, time.Now()); err != nil {
		return nil, err
	}
	env, err := decodeCall[httpOpenRequest](payload)
	if err != nil {
		return nil, err
	}
	stream, ok := e.project.(projectclient.StreamClient)
	if !ok {
		return nil, fmt.Errorf("membertunnel: project HTTP stream is unavailable")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != env.Req.Method || r.URL.Path != env.Req.Path || r.URL.RawQuery != env.Req.RawQuery {
			http.Error(w, "membertunnel: streamed HTTP request does not match delegation", http.StatusForbidden)
			return
		}
		if err := stream.ServeProjectHTTP(ctx, env.Auth, env.Ref, w, r.WithContext(ctx)); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	}), nil
}
