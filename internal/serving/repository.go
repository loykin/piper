package serving

import (
	"context"

	"github.com/loykin/piper/internal/listing"
)

// Repository keeps the deployments of the services. A service has no row of its own:
// Get and List answer what it is, from its deployments.
type Repository interface {
	// Get returns the newest deployment that runs, or else the newest; nil for a
	// name that has none.
	Get(ctx context.Context, projectID, name string) (*Service, error)
	// List returns for each service of projectID what Get does, newest first.
	List(ctx context.Context, projectID string, q listing.Query) (listing.Page[*Service], error)
	// Deployments returns all of a service, newest first.
	Deployments(ctx context.Context, projectID, name string) ([]*Service, error)
	// Add makes svc the newest deployment of its name and returns the older ones
	// that have not ended; those that have go to the history. It is run.ErrDeleted
	// when the files of its run are deleted.
	Add(ctx context.Context, svc *Service) (older []*Service, err error)
	// SetStatus always writes reason alongside status: a status's explanation
	// never outlives the status it explains.
	SetStatus(ctx context.Context, svc *Service, status, reason string) error
	// End records that svc has ended, stopped with reason unless it had failed,
	// and moves it to the history when there is a newer one.
	End(ctx context.Context, svc *Service, reason string) error
	// SetRuntime records what Driver.Deploy assigned (endpoint, namespace). It
	// never touches status, which the runtime may already have reported. They are
	// the deployment's for good: a failed service on K8s may run again at the
	// same address.
	SetRuntime(ctx context.Context, svc *Service) error
	// Delete moves every deployment of the service to the history. They have ended.
	Delete(ctx context.Context, projectID, name string) error
	// ListHistory returns the history rows of projectID that match q, most
	// recently ended first.
	ListHistory(ctx context.Context, projectID string, q listing.Query) (listing.Page[*ServiceHistory], error)
}

// Newest returns the deployment that is wanted of a service, which need not be
// the one that answers (Repository.Get); nil when there is none.
func Newest(ctx context.Context, repo Repository, projectID, name string) (*Service, error) {
	deployments, err := repo.Deployments(ctx, projectID, name)
	if err != nil || len(deployments) == 0 {
		return nil, err
	}
	return deployments[0], nil
}
