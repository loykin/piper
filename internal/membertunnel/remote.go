package membertunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/statsstore"
)

// remoteMemberClient implements memberclient.Client for one enrolled
// Member's connection, sending an RPC per method over the tunnel and
// awaiting the correlated response. Returned by Server.Client.
type remoteMemberClient struct {
	rpcMethods
	memberID string
	token    string
	send     func(*agentpb.HomeMessage) error

	mu      sync.Mutex
	pending map[string]chan *agentpb.MemberRPCResponse
	streams map[string]*httpFrameQueue
	closed  bool
}

func newRemoteMemberClient(memberID, token string, send func(*agentpb.HomeMessage) error) *remoteMemberClient {
	r := &remoteMemberClient{
		memberID: memberID,
		token:    token,
		send:     send,
		pending:  make(map[string]chan *agentpb.MemberRPCResponse),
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
	for id, q := range r.streams {
		q.close()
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

func (r *remoteMemberClient) signingKey() string { return r.token }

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

// rpcMethods implements the typed memberclient.Client methods and the
// buffered project relay over a caller. Both transports embed it.
type rpcMethods struct{ c caller }

func (r rpcMethods) SubmitRun(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.SubmitRunRequest) (memberclient.SubmitRunResponse, error) {
	return call[memberclient.SubmitRunRequest, memberclient.SubmitRunResponse](ctx, r.c, MethodSubmitRun, auth, ref, req)
}

func (r rpcMethods) SubmitSweep(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.SubmitSweepRequest) (memberclient.SubmitSweepResponse, error) {
	return call[memberclient.SubmitSweepRequest, memberclient.SubmitSweepResponse](ctx, r.c, MethodSubmitSweep, auth, ref, req)
}

func (r rpcMethods) ListRuns(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.ListRunsRequest) (memberclient.ListRunsResponse, error) {
	return call[memberclient.ListRunsRequest, memberclient.ListRunsResponse](ctx, r.c, MethodListRuns, auth, ref, req)
}

func (r rpcMethods) ListExperiments(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.ListExperimentsRequest) (memberclient.ListExperimentsResponse, error) {
	return call[memberclient.ListExperimentsRequest, memberclient.ListExperimentsResponse](ctx, r.c, MethodListExperiments, auth, ref, req)
}

func (r rpcMethods) GetRun(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID string) (memberclient.RunDetail, error) {
	return call[string, memberclient.RunDetail](ctx, r.c, MethodGetRun, auth, ref, runID)
}

func (r rpcMethods) CancelRun(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID string) error {
	_, err := call[string, struct{}](ctx, r.c, MethodCancelRun, auth, ref, runID)
	return err
}

func (r rpcMethods) RerunRun(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID string, failedOnly bool) (string, error) {
	return call[RerunRunRequest, string](ctx, r.c, MethodRerunRun, auth, ref, RerunRunRequest{RunID: runID, FailedOnly: failedOnly})
}

func (r rpcMethods) ListSteps(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID string) ([]memberclient.StepSummary, error) {
	return call[string, []memberclient.StepSummary](ctx, r.c, MethodListSteps, auth, ref, runID)
}

func (r rpcMethods) RetryStep(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID, stepName string) (string, error) {
	return call[RetryStepRequest, string](ctx, r.c, MethodRetryStep, auth, ref, RetryStepRequest{RunID: runID, StepName: stepName})
}

func (r rpcMethods) QueryLogs(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.QueryLogsRequest) (memberclient.QueryLogsResponse, error) {
	return call[memberclient.QueryLogsRequest, memberclient.QueryLogsResponse](ctx, r.c, MethodQueryLogs, auth, ref, req)
}

func (r rpcMethods) StatsCapabilities(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) (statsstore.Capabilities, error) {
	return call[struct{}, statsstore.Capabilities](ctx, r.c, MethodStatsCapabilities, auth, ref, struct{}{})
}

func (r rpcMethods) CreateProject(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
	_, err := call[struct{}, struct{}](ctx, r.c, MethodCreateProject, auth, ref, struct{}{})
	return err
}

func (r rpcMethods) DeleteProject(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
	_, err := call[struct{}, struct{}](ctx, r.c, MethodDeleteProject, auth, ref, struct{}{})
	return err
}

func (r rpcMethods) QueryMetrics(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req memberclient.QueryMetricsRequest) (memberclient.QueryMetricsResponse, error) {
	return call[memberclient.QueryMetricsRequest, memberclient.QueryMetricsResponse](ctx, r.c, MethodQueryMetrics, auth, ref, req)
}

func (r rpcMethods) ListArtifacts(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, runID string) ([]any, error) {
	return call[string, []any](ctx, r.c, MethodListArtifacts, auth, ref, runID)
}

func (r rpcMethods) DoProjectRequest(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, req projectclient.Request) (projectclient.Response, error) {
	return call[projectclient.Request, projectclient.Response](ctx, r.c, MethodProjectRequest, auth, ref, req)
}

const artifactChunkSize int64 = 512 << 10

func (r *remoteMemberClient) ServeArtifact(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, request *http.Request, runID, step, artifactPath string) {
	path := artifactRoute(runID, step, artifactPath)
	requestedRange := request.Header.Get("Range")
	var offset int64
	for {
		rangeValue := requestedRange
		if rangeValue == "" {
			rangeValue = fmt.Sprintf("bytes=%d-%d", offset, offset+artifactChunkSize-1)
		}
		response, err := r.DoProjectRequest(ctx, auth, ref, projectclient.Request{
			Method: http.MethodGet, Path: path, Header: http.Header{"Range": []string{rangeValue}},
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if offset == 0 {
			for _, name := range []string{"Accept-Ranges", "Content-Disposition", "Content-Type", "ETag", "Last-Modified"} {
				for _, value := range http.Header(response.Header).Values(name) {
					w.Header().Add(name, value)
				}
			}
			status := response.Status
			if requestedRange == "" && status == http.StatusPartialContent {
				status = http.StatusOK
			}
			w.WriteHeader(status)
		}
		if len(response.Body) > 0 {
			if _, err := w.Write(response.Body); err != nil {
				return
			}
		}
		if requestedRange != "" || response.Status != http.StatusPartialContent {
			return
		}
		total, ok := contentRangeTotal(http.Header(response.Header).Get("Content-Range"))
		offset += int64(len(response.Body))
		if !ok || offset >= total || len(response.Body) == 0 {
			return
		}
	}
}

// artifactRoute is the escaped project-relative route of one run artifact
// file on the Member project router: /runs/{id}/artifacts/{step}/{path…}.
func artifactRoute(runID, step, artifactPath string) string {
	path := "/runs/" + url.PathEscape(runID) + "/artifacts/" + url.PathEscape(step)
	for _, segment := range strings.Split(artifactPath, "/") {
		if segment != "" {
			path += "/" + url.PathEscape(segment)
		}
	}
	return path
}

func contentRangeTotal(value string) (int64, bool) {
	slash := strings.LastIndexByte(value, '/')
	if slash < 0 || slash == len(value)-1 || value[slash+1:] == "*" {
		return 0, false
	}
	total, err := strconv.ParseInt(value[slash+1:], 10, 64)
	return total, err == nil && total >= 0
}

var _ Transport = (*remoteMemberClient)(nil)
