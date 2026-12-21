package serving

import (
	"time"

	"github.com/loykin/piper/internal/history"
)

const (
	StatusStarting = "starting"
	StatusRunning  = "running"
	StatusStopped  = history.StatusStopped
	StatusFailed   = history.StatusFailed
)

// Service represents a deployed ModelService record in the database.
type Service struct {
	ProjectID string `db:"project_id"`
	Name      string `db:"name"`
	RunID     string `db:"run_id"`
	Artifact  string `db:"artifact"`
	Status    string `db:"status"`
	// Reason explains the current status (a failure's cause); replaced by
	// every status write, empty while healthy.
	Reason    string    `db:"reason"`
	Endpoint  string    `db:"endpoint"`
	Namespace string    `db:"namespace"`
	PID       int       `db:"pid"`
	RuntimeID string    `db:"runtime_id"`
	YAML      string    `db:"yaml"`
	CreatedBy string    `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// K8sNamespace returns the Kubernetes namespace for the service, defaulting to "default".
func (s *Service) K8sNamespace() string {
	if s != nil && s.Namespace != "" {
		return s.Namespace
	}
	return "default"
}

// ServiceHistory is an immutable record of a past deployment, written when
// the deployment ends: a redeploy replaces it or the service is deleted.
type ServiceHistory struct {
	history.Record
	RunID    string `db:"run_id"`
	Artifact string `db:"artifact"`
	// Endpoint is where the deployment served while it ran.
	Endpoint  string `db:"endpoint"`
	Namespace string `db:"namespace"`
}
