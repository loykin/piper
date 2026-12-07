// Package federation defines Home-owned directory state. Member execution
// data must not be stored through these interfaces.
package federation

import (
	"time"

	"github.com/loykin/piper/internal/membertunnel"
)

// Member is a configured Member of a Home's directory. Its connection state
// is not stored here: the tunnel server owns it in memory
// (membertunnel.Connection), and the members API joins the two
// (MemberStatus).
type Member struct {
	HomeID    string    `json:"home_id"    db:"home_id"`
	ID        string    `json:"id"         db:"id"`
	Enabled   bool      `json:"enabled"    db:"enabled"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// MemberStatus is one entry of GET /api/system/federation/members: the
// directory entry and the Member's connection state.
type MemberStatus struct {
	*Member
	membertunnel.Connection
}

type AuditEvent struct {
	ID        string    `json:"id"         db:"id"`
	HomeID    string    `json:"home_id"    db:"home_id"`
	Type      string    `json:"type"       db:"type"`
	MemberID  string    `json:"member_id"  db:"member_id"`
	ProjectID string    `json:"project_id" db:"project_id"`
	ActorID   string    `json:"actor_id"   db:"actor_id"`
	Detail    string    `json:"detail"     db:"detail"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

const (
	AuditMemberConnected    = "member.connected"
	AuditMemberDisconnected = "member.disconnected"
	AuditProjectCreated     = "project.created"
)
