// Package membertunnel implements the Member boundary
// (docs/design/control-execution-split.md §1): the Member-side Endpoint that
// verifies every delegated call, and its two transports — the outbound gRPC
// tunnel a remote Member dials to reach its Home (docs/design/federation.md)
// and InProcess for the Local Member in the Home's own process.
//
// Two kinds of call cross it: the typed project lifecycle RPCs
// (memberclient.Client: CreateProject, DeleteProject) and the project HTTP
// stream (MethodProjectHTTP) that carries every other project request.
//
// Deliberately excluded from this package, with a documented reattachment
// point for later: per-Member credential rotation/revocation (today: one
// static token per Member, compared for equality — see server.go) and Home
// HA (exactly one Home process is assumed). Project mutations are durably
// deduplicated by Idempotency-Key on the owning Member's project router, so
// a client can retry one across a reconnect.
package membertunnel

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/pkg/project"
)

// Method names of the typed RPCs, shared by the Member-side dispatch table
// (dispatch.go) and the Home-side callers (remote.go) — each matches a
// memberclient.Client method 1:1.
const (
	MethodCreateProject = "CreateProject"
	MethodDeleteProject = "DeleteProject"
)

// callEnvelope wraps a method's request DTO with the AuthContext/ProjectRef
// Home resolved for this call. Auth is signed and bound to Ref before it
// crosses the tunnel; Member verifies both identity and expiry before
// dispatch. ProjectRef itself is routing data rather than a secret.
type callEnvelope[T any] struct {
	Auth memberclient.AuthContext `json:"auth"`
	Ref  project.ProjectRef       `json:"ref"`
	Req  T                        `json:"req"`
}

// encodeCall marshals (auth, ref, req) into a callEnvelope and returns the
// JSON bytes for a MemberRPCCommand payload. Used on the Home side.
func encodeCall[Req any](auth memberclient.AuthContext, ref project.ProjectRef, req Req) ([]byte, error) {
	return json.Marshal(callEnvelope[Req]{Auth: auth, Ref: ref, Req: req})
}

func verifyCall(payload []byte, key, homeID, memberID, method string, now time.Time) error {
	var env callEnvelope[json.RawMessage]
	if err := json.Unmarshal(payload, &env); err != nil {
		return fmt.Errorf("membertunnel: decode authorization envelope: %w", err)
	}
	if env.Ref.HomeID != homeID || env.Ref.MemberID != memberID {
		return fmt.Errorf("membertunnel: delegated project owner does not match this connection")
	}
	if err := memberclient.VerifyDelegation(env.Auth, env.Ref, method, env.Req, key, now); err != nil {
		return fmt.Errorf("membertunnel: %w", err)
	}
	return nil
}

// decodeCall is the Member-side counterpart, used by dispatch.go.
func decodeCall[Req any](payload []byte) (callEnvelope[Req], error) {
	var env callEnvelope[Req]
	if err := json.Unmarshal(payload, &env); err != nil {
		return env, fmt.Errorf("membertunnel: decode request: %w", err)
	}
	return env, nil
}
