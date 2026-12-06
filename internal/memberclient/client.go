// Package memberclient defines the versioned request/response contract a
// Home uses to reach a Member's Run execution surface (docs/design/federation.md).
// This package must not import pkg/pipeline/run (or any Member-owned
// domain package) — run.Handler depends on Client, so a reverse dependency
// would cycle. DTOs here are therefore standalone types, not aliases of
// run.Run/run.Step (which also carry db tags and storage-layer concerns
// that don't belong in a Member-facing wire contract).
package memberclient

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
	"github.com/loykin/piper/pkg/statsstore"
)

// ErrRunNotFound is returned by any Client method whose runID does not
// resolve to an existing run.
var ErrRunNotFound = errors.New("run not found")

// ErrMemberUnavailable marks transport/routing failures where the owning
// Member cannot currently serve a project. HTTP callers should surface this
// as 503 rather than disguising it as a missing run or a generic 500.
var ErrMemberUnavailable = errors.New("member unavailable")

// AuthContext is the authorization context Home resolves once (via its
// project-membership middleware) and hands to Member on every call, so
// Member never looks up membership itself. Every call, to a remote Member
// and to the in-process Local Member alike, binds the context to a short
// lifetime, operation, payload, and ProjectRef with an HMAC signature that
// the Member endpoint verifies (internal/membertunnel).
type AuthContext struct {
	ActorID     string
	Role        security.ProjectRole
	IssuedAt    time.Time
	ExpiresAt   time.Time
	Operation   string
	PayloadHash string
	Signature   string
}

// Client is the Home-to-Member contract for the Run execution domain — the
// first vertical slice migrated off direct repository access: the Home never
// accesses a Member's execution repository directly (docs/design/federation.md).
// The Home reaches every Member, the Local Member included, through an
// internal/membertunnel transport (in-process or the gRPC tunnel), which
// signs each call; the Member's own implementation sits behind the
// membertunnel Endpoint that verifies it.
type Client interface {
	SubmitRun(ctx context.Context, auth AuthContext, ref project.ProjectRef, req SubmitRunRequest) (SubmitRunResponse, error)
	SubmitSweep(ctx context.Context, auth AuthContext, ref project.ProjectRef, req SubmitSweepRequest) (SubmitSweepResponse, error)
	ListRuns(ctx context.Context, auth AuthContext, ref project.ProjectRef, req ListRunsRequest) (ListRunsResponse, error)
	ListExperiments(ctx context.Context, auth AuthContext, ref project.ProjectRef, req ListExperimentsRequest) (ListExperimentsResponse, error)
	GetRun(ctx context.Context, auth AuthContext, ref project.ProjectRef, runID string) (RunDetail, error)
	CancelRun(ctx context.Context, auth AuthContext, ref project.ProjectRef, runID string) error
	RerunRun(ctx context.Context, auth AuthContext, ref project.ProjectRef, runID string, failedOnly bool) (newRunID string, err error)
	ListSteps(ctx context.Context, auth AuthContext, ref project.ProjectRef, runID string) ([]StepSummary, error)
	RetryStep(ctx context.Context, auth AuthContext, ref project.ProjectRef, runID, stepName string) (newRunID string, err error)
	QueryLogs(ctx context.Context, auth AuthContext, ref project.ProjectRef, req QueryLogsRequest) (QueryLogsResponse, error)
	StatsCapabilities(ctx context.Context, auth AuthContext, ref project.ProjectRef) (statsstore.Capabilities, error)
	// CreateProject creates the owner's own projects row (the parent of every
	// project-owned row there) before the Home writes the directory entry. It
	// is idempotent: an existing row answers success and keeps its
	// created_at. An unreachable Member fails it and the Home answers 503
	// without writing the directory.
	CreateProject(ctx context.Context, auth AuthContext, ref project.ProjectRef) error
	// DeleteProject runs the full project delete on the Member that owns the
	// project: it stops the project's live workloads, purges its statistics,
	// removes its storage prefix and local directories, and deletes its own
	// projects row (whose ON DELETE CASCADE removes the project-owned rows).
	// The Home deletes its directory entry afterwards.
	DeleteProject(ctx context.Context, auth AuthContext, ref project.ProjectRef) error
	QueryMetrics(ctx context.Context, auth AuthContext, ref project.ProjectRef, req QueryMetricsRequest) (QueryMetricsResponse, error)
	ListArtifacts(ctx context.Context, auth AuthContext, ref project.ProjectRef, runID string) ([]any, error)
	// ServeArtifact streams bytes directly to w — deliberately not a
	// request/response DTO. Forcing a large artifact download through a
	// buffered struct would be wasteful; this mirrors the existing
	// run.ArtifactProvider.ServeDownload shape.
	ServeArtifact(ctx context.Context, auth AuthContext, ref project.ProjectRef, w http.ResponseWriter, r *http.Request, runID, step, path string)
}

type QueryLogsRequest struct {
	RunID    string    `json:"run_id"`
	StepName string    `json:"step_name"`
	Cursor   string    `json:"cursor,omitempty"`
	Since    time.Time `json:"since,omitempty"`
	Until    time.Time `json:"until,omitempty"`
	Search   string    `json:"search,omitempty"`
	Limit    int       `json:"limit,omitempty"`
}

type QueryLogsResponse struct {
	Lines      []statsstore.LogLine `json:"lines"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

type QueryMetricsRequest struct {
	RunID    string    `json:"run_id"`
	StepName string    `json:"step_name,omitempty"`
	Keys     []string  `json:"keys,omitempty"`
	Cursor   string    `json:"cursor,omitempty"`
	Since    time.Time `json:"since,omitempty"`
	Until    time.Time `json:"until,omitempty"`
	Limit    int       `json:"limit,omitempty"`
}

type QueryMetricsResponse struct {
	Points     []statsstore.MetricPoint `json:"points"`
	NextCursor string                   `json:"next_cursor,omitempty"`
}
