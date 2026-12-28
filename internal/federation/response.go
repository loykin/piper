package federation

import (
	"time"

	"github.com/loykin/piper/internal/membertunnel"
)

// The federation directory's HTTP response bodies, built only by their
// constructors; handlers never serialize Member or AuditEvent.

// MemberResponse is one entry of GET /api/system/federation/members: the
// directory entry and the Member's connection state.
type MemberResponse struct {
	HomeID         string                       `json:"home_id"`
	ID             string                       `json:"id"`
	Enabled        bool                         `json:"enabled"`
	Connection     membertunnel.ConnectionState `json:"connection"`
	Runtime        string                       `json:"runtime"`
	ConnectedAt    *time.Time                   `json:"connected_at"`
	DisconnectedAt *time.Time                   `json:"disconnected_at"`
	CreatedAt      time.Time                    `json:"created_at"`
	UpdatedAt      time.Time                    `json:"updated_at"`
}

// NewMemberResponse joins m with its connection state.
func NewMemberResponse(m *Member, conn membertunnel.Connection) MemberResponse {
	return MemberResponse{
		HomeID:         m.HomeID,
		ID:             m.ID,
		Enabled:        m.Enabled,
		Connection:     conn.State,
		Runtime:        conn.Runtime,
		ConnectedAt:    conn.ConnectedAt,
		DisconnectedAt: conn.DisconnectedAt,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}
}

// AuditEventResponse is the API shape of a federation audit event.
type AuditEventResponse struct {
	ID        string    `json:"id"`
	HomeID    string    `json:"home_id"`
	Type      string    `json:"type"`
	MemberID  string    `json:"member_id"`
	ProjectID string    `json:"project_id"`
	ActorID   string    `json:"actor_id"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// NewAuditEventResponses builds the API shape of each event; never nil.
func NewAuditEventResponses(events []*AuditEvent) []AuditEventResponse {
	out := make([]AuditEventResponse, 0, len(events))
	for _, e := range events {
		out = append(out, AuditEventResponse(*e))
	}
	return out
}
