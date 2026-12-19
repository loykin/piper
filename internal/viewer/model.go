package viewer

import "time"

type Status string

const (
	StatusStarting Status = "starting"
	StatusRunning  Status = "running"
	StatusFailed   Status = "failed"
	StatusStopped  Status = "stopped"
)

// DefaultTTL is how long a viewer lives after creation.
const DefaultTTL = 2 * time.Hour

type Viewer struct {
	ID        string     `db:"id"`
	ProjectID string     `db:"project_id"`
	Type      string     `db:"type"`
	RunID     string     `db:"run_id"`
	StepName  string     `db:"step_name"`
	Artifact  string     `db:"artifact"`
	Status    Status     `db:"status"`
	Endpoint  string     `db:"endpoint"`
	PID       int        `db:"pid"`
	WorkDir   string     `db:"work_dir"`
	CreatedAt time.Time  `db:"created_at"`
	UpdatedAt time.Time  `db:"updated_at"`
	ExpiresAt *time.Time `db:"expires_at"`
}

// ProxyURL returns the path prefix used to proxy this viewer.
func (v *Viewer) ProxyURL(projectID string) string {
	return "/projects/" + projectID + "/viewers/" + v.ID + "/proxy/"
}

// Response is the API shape of a viewer: the record plus the path its UI is
// proxied at. The process id and work directory stay on the server.
type Response struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"project_id"`
	Type      string     `json:"type"`
	RunID     string     `json:"run_id"`
	StepName  string     `json:"step_name"`
	Artifact  string     `json:"artifact"`
	Status    Status     `json:"status"`
	Endpoint  string     `json:"endpoint,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	URL       string     `json:"url"`
}

// NewResponse builds the API shape of v in projectID.
func NewResponse(projectID string, v *Viewer) Response {
	return Response{
		ID:        v.ID,
		ProjectID: v.ProjectID,
		Type:      v.Type,
		RunID:     v.RunID,
		StepName:  v.StepName,
		Artifact:  v.Artifact,
		Status:    v.Status,
		Endpoint:  v.Endpoint,
		CreatedAt: v.CreatedAt,
		UpdatedAt: v.UpdatedAt,
		ExpiresAt: v.ExpiresAt,
		URL:       v.ProxyURL(projectID),
	}
}

// OpenRequest is the body of POST /runs/{id}/artifacts/{step}/{artifact}/view.
type OpenRequest struct {
	Type string `json:"type" binding:"required"`
}
