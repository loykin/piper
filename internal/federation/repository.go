package federation

import (
	"context"
	"errors"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/project"
)

var ErrMemberNotConfigured = errors.New("federation: member is not configured")

// Repository persists only the Home control-plane directory and its audit
// trail. Enrollment secrets and Member-owned execution records are excluded.
type Repository interface {
	SyncConfiguredMembers(ctx context.Context, homeID string, memberIDs []string, at time.Time) error
	// RecordMemberConnection appends a member.connected or
	// member.disconnected audit event for a configured Member.
	RecordMemberConnection(ctx context.Context, homeID, memberID string, connected bool, at time.Time) error
	CreateProject(ctx context.Context, homeID string, value *project.Project, actorID string) error
	// ListMembers returns the Home's directory, enabled Members first, then
	// by id.
	ListMembers(ctx context.Context, homeID string, q listing.Query) (listing.Page[*Member], error)
	ListAuditEvents(ctx context.Context, homeID string, q listing.Query) (listing.Page[*AuditEvent], error)
}
