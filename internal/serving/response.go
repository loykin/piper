package serving

import (
	"time"

	"github.com/loykin/piper/internal/redact"
)

// The serving domain's HTTP request and response bodies. A response is
// built only by its constructor, which decides the wire shape and
// redaction; handlers never serialize Service or ServiceHistory.

// ServiceResponse is the API shape of a deployed service: its spec YAML
// redacted.
type ServiceResponse struct {
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	RunID     string    `json:"run_id"`
	Artifact  string    `json:"artifact"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason"`
	Endpoint  string    `json:"endpoint"`
	Namespace string    `json:"namespace,omitempty"`
	PID       int       `json:"pid"`
	RuntimeID string    `json:"runtime_id,omitempty"`
	YAML      string    `json:"yaml"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewServiceResponse builds the API shape of s.
func NewServiceResponse(s *Service) ServiceResponse {
	return ServiceResponse{
		ProjectID: s.ProjectID,
		Name:      s.Name,
		RunID:     s.RunID,
		Artifact:  s.Artifact,
		Status:    s.Status,
		Reason:    s.Reason,
		Endpoint:  s.Endpoint,
		Namespace: s.Namespace,
		PID:       s.PID,
		RuntimeID: s.RuntimeID,
		YAML:      redact.String(s.YAML),
		CreatedBy: s.CreatedBy,
		CreatedAt: s.CreatedAt,
		UpdatedAt: s.UpdatedAt,
	}
}

// NewServiceResponses builds the API shape of each service; never nil.
func NewServiceResponses(services []*Service) []ServiceResponse {
	out := make([]ServiceResponse, 0, len(services))
	for _, s := range services {
		out = append(out, NewServiceResponse(s))
	}
	return out
}

// ServiceHistoryResponse is the API shape of a past deployment: its spec
// YAML redacted, as for a live service.
type ServiceHistoryResponse struct {
	ID         int       `json:"id"`
	ProjectID  string    `json:"project_id"`
	Name       string    `json:"name"`
	RunID      string    `json:"run_id"`
	Artifact   string    `json:"artifact"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason"`
	Endpoint   string    `json:"endpoint"`
	Namespace  string    `json:"namespace,omitempty"`
	PID        int       `json:"pid"`
	YAML       string    `json:"yaml"`
	CreatedBy  string    `json:"created_by,omitempty"`
	DeployedAt time.Time `json:"deployed_at"`
	StoppedAt  time.Time `json:"stopped_at"`
}

// NewServiceHistoryResponses builds the API shape of each history entry;
// never nil.
func NewServiceHistoryResponses(history []*ServiceHistory) []ServiceHistoryResponse {
	out := make([]ServiceHistoryResponse, 0, len(history))
	for _, h := range history {
		out = append(out, ServiceHistoryResponse{
			ID:         h.ID,
			ProjectID:  h.ProjectID,
			Name:       h.Name,
			RunID:      h.RunID,
			Artifact:   h.Artifact,
			Status:     h.Status,
			Reason:     h.Reason,
			Endpoint:   h.Endpoint,
			Namespace:  h.Namespace,
			PID:        h.PID,
			YAML:       redact.String(h.YAML),
			CreatedBy:  h.CreatedBy,
			DeployedAt: h.DeployedAt,
			StoppedAt:  h.StoppedAt,
		})
	}
	return out
}

// CreateRequest is the body of POST /services.
type CreateRequest struct {
	YAML string `json:"yaml"`
}
