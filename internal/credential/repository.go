package credential

import (
	"context"

	"github.com/loykin/piper/internal/listing"
)

// Filter is a part of the credentials of a project.
type Filter struct {
	Kind Kind // "" is every kind
	listing.Query
}

type Repository interface {
	// List returns credential metadata for projectID, ordered by name.
	List(ctx context.Context, projectID string, f Filter) (listing.Page[*Metadata], error)
	Get(ctx context.Context, projectID, name string) (*Metadata, error)
	Create(ctx context.Context, meta *Metadata, encrypted []byte) error
	Rotate(ctx context.Context, projectID, name string, encrypted []byte, keys []string) error
	Patch(ctx context.Context, projectID, name string, req PatchRequest) error
	Delete(ctx context.Context, projectID, name string) error
	GetValue(ctx context.Context, projectID, name string) ([]byte, error)
	MarkUsed(ctx context.Context, projectID, name string) error
	RecordTestResult(ctx context.Context, projectID, name string, ok bool, message string) error
}
