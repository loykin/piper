package serving

import "time"

const (
	StatusStarting = "starting"
	StatusRunning  = "running"
	StatusStopped  = "stopped"
	StatusFailed   = "failed"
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

// ServiceHistory is an immutable record of a past deployment, written when a service is deleted.
type ServiceHistory struct {
	ID         int       `db:"id"`
	ProjectID  string    `db:"project_id"`
	Name       string    `db:"name"`
	RunID      string    `db:"run_id"`
	Artifact   string    `db:"artifact"`
	Status     string    `db:"status"`
	Reason     string    `db:"reason"`
	Endpoint   string    `db:"endpoint"`
	Namespace  string    `db:"namespace"`
	PID        int       `db:"pid"`
	YAML       string    `db:"yaml"`
	CreatedBy  string    `db:"created_by"`
	DeployedAt time.Time `db:"deployed_at"`
	StoppedAt  time.Time `db:"stopped_at"`
}
