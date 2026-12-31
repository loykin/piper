// Package runrequest owns what an MCP client asks to run: runs of a saved
// template version, which start at once or after a project admin approves
// them, as the project's execution policy says.
package runrequest

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/template"
)

// A request ends started, failed (it could not start), denied or cancelled.
// What the runs do after that is theirs.
const (
	StatusAwaitingApproval = "awaiting_approval"
	StatusStarting         = "starting"
	StatusStarted          = "started"
	StatusFailed           = "failed"
	StatusDenied           = "denied"
	StatusCancelled        = "cancelled"
)

var (
	ErrNotFound  = errors.New("run request not found")
	ErrForbidden = errors.New("only an admin can cancel another user's run request")
	ErrKeyReused = errors.New("this idempotency_key was used for a different request")
	ErrDisabled  = errors.New("agents may not start runs: the execution policy of this project is disabled")
	ErrTooMany   = errors.New("too many run requests of this project wait for approval")
	// ErrDecided refuses a second decision; it is wrapped with the status.
	ErrDecided = errors.New("this run request no longer waits for approval")
)

// Request is one row of run_requests.
type Request struct {
	ProjectID         string     `db:"project_id"`
	ID                string     `db:"id"`
	TemplateVersionID string     `db:"template_version_id"`
	TemplateName      string     `db:"template_name"`
	TemplateVersion   int        `db:"template_version"`
	Experiment        string     `db:"experiment"`
	RunsJSON          string     `db:"runs_json"`
	Status            string     `db:"status"`
	Error             string     `db:"error"`
	RunIDsJSON        string     `db:"run_ids_json"`
	RequestedBy       string     `db:"requested_by"`
	ClientID          string     `db:"client_id"`
	IdempotencyKey    string     `db:"idempotency_key"`
	DecidedBy         string     `db:"decided_by"`
	DecidedAt         *time.Time `db:"decided_at"`
	CreatedAt         time.Time  `db:"created_at"`
	UpdatedAt         time.Time  `db:"updated_at"`
}

func (r *Request) trials() (trials []template.SweepTrial, err error) {
	err = json.Unmarshal([]byte(r.RunsJSON), &trials)
	return trials, err
}

// Repository persists requests. Get and FindByKey return nil for none.
type Repository interface {
	// Create returns ErrKeyReused when the requester used the key already.
	Create(ctx context.Context, r *Request) error
	Get(ctx context.Context, projectID, id string) (*Request, error)
	FindByKey(ctx context.Context, projectID, requestedBy, key string) (*Request, error)
	// List returns the newest first.
	List(ctx context.Context, projectID string, q listing.Query) (listing.Page[*Request], error)
	// Count counts the requests with status.
	Count(ctx context.Context, projectID, status string) (int, error)
	// ListStarting returns the requests of every project that were starting.
	ListStarting(ctx context.Context) ([]*Request, error)
	// Move writes r's outcome if the stored status is still from, and says
	// whether it was: of two decisions at once, one wins.
	Move(ctx context.Context, from string, r *Request) (bool, error)
}

// Response is the API shape of a request.
type Response struct {
	ID                string                `json:"id"`
	ProjectID         string                `json:"project_id"`
	TemplateVersionID string                `json:"template_version_id"`
	TemplateName      string                `json:"template_name"`
	TemplateVersion   int                   `json:"template_version"`
	Experiment        string                `json:"experiment,omitempty"`
	Runs              []template.SweepTrial `json:"runs"`
	Status            string                `json:"status"`
	Error             string                `json:"error,omitempty"`
	RunIDs            []string              `json:"run_ids"`
	RequestedBy       string                `json:"requested_by,omitempty"`
	ClientID          string                `json:"client_id,omitempty"`
	DecidedBy         string                `json:"decided_by,omitempty"`
	DecidedAt         *time.Time            `json:"decided_at,omitempty"`
	CreatedAt         time.Time             `json:"created_at"`
	UpdatedAt         time.Time             `json:"updated_at"`
}

// NewResponse builds the API shape of r.
func NewResponse(r *Request) Response {
	runs, _ := r.trials()
	ids := []string{}
	_ = json.Unmarshal([]byte(r.RunIDsJSON), &ids)
	return Response{
		ID: r.ID, ProjectID: r.ProjectID, TemplateVersionID: r.TemplateVersionID, TemplateName: r.TemplateName, TemplateVersion: r.TemplateVersion,
		Experiment: r.Experiment, Runs: runs, Status: r.Status, Error: r.Error, RunIDs: ids, RequestedBy: r.RequestedBy, ClientID: r.ClientID,
		DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// NewResponses is NewResponse for a list.
func NewResponses(requests []*Request) []Response {
	out := make([]Response, 0, len(requests))
	for _, r := range requests {
		out = append(out, NewResponse(r))
	}
	return out
}
