package serving

import (
	"context"
	"time"

	"github.com/loykin/piper/internal/listing"
)

// Repository is the persistence interface for Service records.
type Repository interface {
	Get(ctx context.Context, projectID, name string) (*Service, error)
	// Upsert writes the row of a deployment, in place of one of the same name;
	// run.ErrDeleted when the files of its run are deleted.
	Upsert(ctx context.Context, svc *Service) error
	// SetStatusEndpoint always writes reason alongside status: a status's
	// explanation never outlives the status it explains.
	SetStatusEndpoint(ctx context.Context, projectID, name, status, reason, endpoint string) error
	// SetRuntime records what Driver.Deploy assigned (endpoint, namespace)
	// on the row Manager wrote before deploying. It never
	// touches status, which the runtime may already have reported. They are
	// the deployment's until the next one: a failed service on K8s may run
	// again at the same address.
	SetRuntime(ctx context.Context, svc *Service) error
	// List returns services for projectID, newest first.
	List(ctx context.Context, projectID string, q listing.Query) (listing.Page[*Service], error)
	Delete(ctx context.Context, projectID, name string) error
	// AppendHistory records svc, a deployment that has ended, in
	// service_history. svc carries the end status (history.Record's rule) and
	// ended at its UpdatedAt; the manager builds it when a redeploy replaces
	// the deployment, and Delete archives the stopped row.
	AppendHistory(ctx context.Context, svc *Service) error
	// ListHistory returns the history rows of projectID that match q, most
	// recently ended first.
	ListHistory(ctx context.Context, projectID string, q listing.Query) (listing.Page[*ServiceHistory], error)
	// PurgeHistoryBefore deletes service_history rows whose stopped_at is
	// strictly before cutoff, across all projects, and returns the number of
	// rows removed. Used by the retention.Purge job.
	PurgeHistoryBefore(ctx context.Context, cutoff time.Time) (int64, error)
}
