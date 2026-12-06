// Package membertunnel implements the Member boundary
// (docs/design/control-execution-split.md §1): the Member-side Endpoint that
// verifies every delegated call, and its two transports — the outbound gRPC
// tunnel a remote Member dials to reach its Home (docs/design/federation.md)
// and InProcess for the Local Member in the Home's own process.
//
// Deliberately excluded from this package, with a documented reattachment
// point for later: per-Member credential rotation/revocation (today: one
// static token per Member, compared for equality — see server.go) and Home
// HA (exactly one Home process is assumed). SubmitRun and generic project
// mutations are durably deduplicated by the owning Member and can be retried
// across a reconnect.
package membertunnel

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/pkg/project"
)

// Method names shared by the Member-side dispatch table (dispatch.go) and
// the Home-side callers (remote.go, inprocess.go) — each must match a
// memberclient.Client method 1:1. ServeArtifact has no dedicated method:
// the tunnel reads ranged chunks through MethodProjectRequest (remote.go),
// the in-process transport streams it through MethodProjectHTTP.
const (
	MethodSubmitRun         = "SubmitRun"
	MethodSubmitSweep       = "SubmitSweep"
	MethodListRuns          = "ListRuns"
	MethodListExperiments   = "ListExperiments"
	MethodGetRun            = "GetRun"
	MethodCancelRun         = "CancelRun"
	MethodRerunRun          = "RerunRun"
	MethodListSteps         = "ListSteps"
	MethodRetryStep         = "RetryStep"
	MethodQueryLogs         = "QueryLogs"
	MethodQueryMetrics      = "QueryMetrics"
	MethodStatsCapabilities = "StatsCapabilities"
	MethodCreateProject     = "CreateProject"
	MethodDeleteProject     = "DeleteProject"
	MethodListArtifacts     = "ListArtifacts"
	MethodProjectRequest    = "ProjectRequest"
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

// Wrapper request DTOs for memberclient.Client methods that take more than
// one trailing argument after (ctx, auth, ref) — the wire envelope needs a
// single Req value per call. Methods with zero or one trailing argument use
// that argument (or struct{}) directly as Req; see dispatch.go/remote.go.
type (
	RerunRunRequest struct {
		RunID      string `json:"run_id"`
		FailedOnly bool   `json:"failed_only"`
	}
	RetryStepRequest struct {
		RunID    string `json:"run_id"`
		StepName string `json:"step_name"`
	}
)

// Named aliases keep generic dispatch instantiations readable.
type (
	queryLogsResponse    = memberclient.QueryLogsResponse
	queryMetricsResponse = memberclient.QueryMetricsResponse
)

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
