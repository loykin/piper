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

// Service is one deployment of a ModelService. Read by name alone, it is what the
// service is now (Repository.Get).
type Service struct {
	ProjectID string `db:"project_id"`
	Name      string `db:"name"`
	// ID tells the deployment from the others of its name. It is empty for one
	// from before deployments had ids, and its workload carries none either.
	ID       string `db:"id"`
	Number   int    `db:"number"` // the newest has the highest
	RunID    string `db:"run_id"`
	Artifact string `db:"artifact"`
	Status   string `db:"status"`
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

// server is the deployment as its driver knows it.
func (s *Service) server() folderserver.Server {
	return folderserver.Server{ProjectID: s.ProjectID, Name: s.Name, Deployment: s.ID, YAML: s.YAML}
}

// K8sNamespace returns the Kubernetes namespace for the service, defaulting to "default".
func (s *Service) K8sNamespace() string {
	if s != nil && s.Namespace != "" {
		return s.Namespace
	}
	return "default"
}

// ServiceHistory is an immutable record of a past deployment, written when
// the deployment has ended and there is a newer one, or the service is deleted.
type ServiceHistory struct {
	history.Record
	RunID    string `db:"run_id"`
	Artifact string `db:"artifact"`
	// Endpoint is where the deployment served while it ran.
	Endpoint  string `db:"endpoint"`
	Namespace string `db:"namespace"`
}
