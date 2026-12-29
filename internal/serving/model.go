package serving

import (
	"time"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/history"
)

const (
	StatusStarting = folderserver.StatusStarting
	StatusRunning  = folderserver.StatusRunning
	StatusStopped  = folderserver.StatusStopped
	StatusFailed   = folderserver.StatusFailed
)

// ResolvedModel is the model folder of one deployment.
type ResolvedModel struct {
	// RunID is the run the artifact came from; empty for an upload.
	RunID  string
	Folder folderserver.Folder
}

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
	YAML      string    `db:"yaml"`
	CreatedBy string    `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// server is the service as its driver knows it.
func (s *Service) server() folderserver.Server {
	return folderserver.Server{ProjectID: s.ProjectID, Name: s.Name, YAML: s.YAML}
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
