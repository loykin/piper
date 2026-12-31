package tensorboard

import (
	"context"
	"errors"
	"time"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/listing"
)

const (
	StatusStarting = folderserver.StatusStarting
	StatusRunning  = folderserver.StatusRunning
	StatusStopped  = folderserver.StatusStopped
	StatusFailed   = folderserver.StatusFailed
)

// ErrExists is a name in use in the project.
var ErrExists = errors.New("tensorboard already exists")

// TensorBoard is the record of one: it lives until it is deleted.
type TensorBoard struct {
	ProjectID string `db:"project_id"`
	Name      string `db:"name"`
	RunID     string `db:"run_id"`   // the run whose logs it shows, also after a restart
	Artifact  string `db:"artifact"` // "<step>/<artifact>"
	Status    string `db:"status"`
	// Reason explains the status (a failure's cause); empty while healthy.
	Reason    string    `db:"reason"`
	Endpoint  string    `db:"endpoint"`
	Namespace string    `db:"namespace"`
	YAML      string    `db:"yaml"`
	CreatedBy string    `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// server is the TensorBoard as its driver knows it.
func (tb *TensorBoard) server() folderserver.Server {
	return folderserver.Server{ProjectID: tb.ProjectID, Name: tb.Name, YAML: tb.YAML}
}

// Repository is the persistence interface for TensorBoard records.
type Repository interface {
	// Create answers ErrExists for a name in use in the project, and
	// run.ErrDeleted when the files of its run are deleted.
	Create(ctx context.Context, tb *TensorBoard) error
	// Get returns nil for a name that does not exist.
	Get(ctx context.Context, projectID, name string) (*TensorBoard, error)
	// List returns those of projectID, newest first.
	List(ctx context.Context, projectID string, q listing.Query) (listing.Page[*TensorBoard], error)
	// SetStatus writes status with its reason. An empty endpoint keeps the stored one.
	SetStatus(ctx context.Context, projectID, name, status, reason, endpoint string) error
	// SetPlacement records where the driver put it. It does not touch the status,
	// which the runtime may already have reported.
	SetPlacement(ctx context.Context, projectID, name string, placed folderserver.Placement) error
	Delete(ctx context.Context, projectID, name string) error
}
