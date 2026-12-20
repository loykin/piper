package serving

import (
	"context"
	"time"

	"github.com/loykin/piper/internal/history"
)

// Repository is the persistence interface for Service records.
type Repository interface {
	Create(ctx context.Context, svc *Service) error
	Get(ctx context.Context, projectID, name string) (*Service, error)
	Update(ctx context.Context, svc *Service) error
	Upsert(ctx context.Context, svc *Service) error
	// SetStatus and SetStatusEndpoint always write reason alongside status:
	// a status's explanation never outlives the status it explains.
	SetStatus(ctx context.Context, projectID, name, status, reason string) error
	SetStatusEndpoint(ctx context.Context, projectID, name, status, reason, endpoint string) error
	// SetRuntime records what Driver.Deploy assigned (endpoint, namespace,
	// pid, runtime_id) on the row Manager wrote before deploying. It never
	// touches status, which the runtime may already have reported; endpoint
	// and pid stay cleared when that report was stopped or failed.
	SetRuntime(ctx context.Context, svc *Service) error
	// List returns services for projectID, newest first. limit 0 means no
	// limit (return everything); offset is only meaningful when limit > 0.
	List(ctx context.Context, projectID string, limit, offset int) ([]*Service, error)
	// Count returns the total number of services for projectID, ignoring
	// limit/offset.
	Count(ctx context.Context, projectID string) (int, error)
	Delete(ctx context.Context, projectID, name string) error
	// AppendHistory records svc, a deployment that has ended, in
	// service_history, stamped with the current time as its end. svc carries
	// the end status (history.Record's rule); the manager builds it when a
	// redeploy replaces the deployment, and Delete archives the stopped row.
	AppendHistory(ctx context.Context, svc *Service) error
	// ListHistory returns the history rows of projectID that match f, most
	// recently ended first.
	ListHistory(ctx context.Context, projectID string, f history.Filter) ([]*ServiceHistory, error)
	// CountHistory returns the number of history rows of projectID that
	// match f's name, ignoring its limit and offset.
	CountHistory(ctx context.Context, projectID string, f history.Filter) (int, error)
	// PurgeHistoryBefore deletes service_history rows whose stopped_at is
	// strictly before cutoff, across all projects, and returns the number of
	// rows removed. Used by the retention.TTLPurge job.
	PurgeHistoryBefore(ctx context.Context, cutoff time.Time) (int64, error)
}
