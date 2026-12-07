package membertunnel

import (
	"context"
	"fmt"
	"net/http"
	"sync"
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
//
// Each delegation is accepted once: the endpoint keeps the nonce of every
// delegation it accepted until that delegation expires, and refuses a
// nonce it holds. The set is bounded by the delegations accepted within one
// DelegationTTL and is pruned by expiry.
type Endpoint struct {
	homeID   string
	memberID string
	key      string
	member   memberclient.Client
	project  projectclient.StreamClient

	mu     sync.Mutex
	seen   map[string]time.Time // nonce → its delegation's expiry
	pruned time.Time
}

// NewEndpoint builds the endpoint of Member memberID of Home homeID. key is
// the delegation signing key shared with the Home: for a remote Member the
// key derived at enrollment for this connection, for the Local Member a
// per-transport random key. member serves the project lifecycle RPCs;
// project serves the project HTTP stream.
func NewEndpoint(homeID, memberID, key string, member memberclient.Client, project projectclient.StreamClient) *Endpoint {
	return &Endpoint{homeID: homeID, memberID: memberID, key: key, member: member, project: project, seen: make(map[string]time.Time)}
}

// verify checks one call's delegation (verifyCall) and that its nonce has
// not been used.
func (e *Endpoint) verify(payload []byte, method string) error {
	now := time.Now()
	auth, err := verifyCall(payload, e.key, e.homeID, e.memberID, method, now)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if now.Sub(e.pruned) >= time.Second {
		for nonce, expires := range e.seen {
			if !now.Before(expires) {
				delete(e.seen, nonce)
			}
		}
		e.pruned = now
	}
	if _, used := e.seen[auth.Nonce]; used {
		return fmt.Errorf("membertunnel: delegated authorization was already used")
	}
	e.seen[auth.Nonce] = auth.ExpiresAt
	return nil
}

// Call verifies one RPC call (the encoded callEnvelope of method) and
// dispatches it to the Member. The result is the encoded response.
func (e *Endpoint) Call(ctx context.Context, method string, payload []byte) ([]byte, error) {
	if err := e.verify(payload, method); err != nil {
		return nil, err
	}
	return dispatch(ctx, e.member, method, payload)
}

// OpenHTTP verifies the delegation of one project HTTP stream and returns
// the handler that serves the single request it names, under ctx (the
// stream's lifetime). A request whose method, path or query differ from
// the signed ones answers 403, so a delegation for one path cannot be
// replayed against another.
func (e *Endpoint) OpenHTTP(ctx context.Context, payload []byte) (http.Handler, error) {
	if err := e.verify(payload, MethodProjectHTTP); err != nil {
		return nil, err
	}
	env, err := decodeCall[httpOpenRequest](payload)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != env.Req.Method || r.URL.Path != env.Req.Path || r.URL.RawQuery != env.Req.RawQuery {
			http.Error(w, "membertunnel: streamed HTTP request does not match delegation", http.StatusForbidden)
			return
		}
		if err := e.project.ServeProjectHTTP(ctx, env.Auth, env.Ref, w, r.WithContext(ctx)); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	}), nil
}
