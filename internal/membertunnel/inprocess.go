package membertunnel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/tunnelproxy"
	"github.com/loykin/piper/pkg/project"
)

// Transport is the Home side of one Member: the typed run RPCs, the
// buffered project relay and the project HTTP stream. The tunnel
// (Server.Client) and InProcess implement it; the Home reaches every Member,
// local or remote, only through one.
type Transport interface {
	memberclient.Client
	projectclient.Client
	projectclient.StreamClient
}

// InProcess is the transport of the Local Member, the execution plane that
// runs in the Home's own process (docs/design/control-execution-split.md
// §1). It signs every call exactly as the tunnel does and hands the same
// envelope to the Member's Endpoint, which verifies it with the same code;
// only the framing is skipped. HTTP streams pass the caller's real
// ResponseWriter and request, after the same credential stripping.
//
// The signing key is 32 random bytes made when the transport is built. It
// is never stored or configured, and it is not the enrollment token of any
// remote Member.
type InProcess struct {
	rpcMethods
	key      string
	endpoint *Endpoint
}

// NewInProcess builds the in-process transport to the Local Member
// (project.LocalMemberID) of Home homeID. member and projectAPI are the
// Member's own implementation; only the Endpoint calls them.
func NewInProcess(homeID string, member memberclient.Client, projectAPI projectclient.Client) *InProcess {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // crypto/rand.Read never fails (Go 1.24+).
	key := hex.EncodeToString(raw)
	t := &InProcess{key: key, endpoint: NewEndpoint(homeID, project.LocalMemberID, key, member, projectAPI)}
	t.rpcMethods = rpcMethods{c: t}
	return t
}

func (t *InProcess) signingKey() string { return t.key }

// roundTrip calls the Endpoint synchronously. Its error crosses the same
// RPC error encoding as the tunnel's, so callers see the same sentinels.
func (t *InProcess) roundTrip(ctx context.Context, method string, payload []byte) ([]byte, error) {
	response, err := t.endpoint.Call(ctx, method, payload)
	if err != nil {
		return nil, memberclient.DecodeRPCError(memberclient.EncodeRPCError(err))
	}
	return response, nil
}

// ServeProjectHTTP relays one project request to the Local Member with a
// signed delegation bound to its method, path and query.
func (t *InProcess) ServeProjectHTTP(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	clone := req.Clone(ctx)
	payload, err := signedHTTPPayload(auth, ref, clone, t.key)
	if err != nil {
		return err
	}
	handler, err := t.endpoint.OpenHTTP(ctx, payload)
	if err != nil {
		return err
	}
	tunnelproxy.StripPiperCredentials(clone.Header)
	handler.ServeHTTP(w, clone)
	return nil
}

// ServeArtifact streams one run artifact file from the Local Member's
// project router (GET /projects/{p}/runs/{id}/artifacts/{step}/{path}).
func (t *InProcess) ServeArtifact(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, r *http.Request, runID, step, artifactPath string) {
	target, err := url.Parse("/projects/" + url.PathEscape(ref.ProjectID) + artifactRoute(runID, step, artifactPath))
	if err != nil {
		http.Error(w, "invalid artifact path", http.StatusBadRequest)
		return
	}
	target.RawQuery = r.URL.RawQuery
	clone := r.Clone(ctx)
	clone.URL = target
	clone.RequestURI = ""
	clone.Method = http.MethodGet
	if err := t.ServeProjectHTTP(ctx, auth, ref, w, clone); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
}

var _ Transport = (*InProcess)(nil)
