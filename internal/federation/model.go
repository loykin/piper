// Package federation defines Home-owned directory state. Member execution
// data must not be stored through these interfaces.
package federation

import "time"

// Member is a configured Member of a Home's directory. Its connection state
// is not stored here: the tunnel server owns it in memory
// (membertunnel.Connection), and the members API joins the two
// (MemberResponse).
type Member struct {
	HomeID    string    `db:"home_id"`
	ID        string    `db:"id"`
	Enabled   bool      `db:"enabled"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

type AuditEvent struct {
	ID        string    `db:"id"`
	HomeID    string    `db:"home_id"`
	Type      string    `db:"type"`
	MemberID  string    `db:"member_id"`
	ProjectID string    `db:"project_id"`
	ActorID   string    `db:"actor_id"`
	Detail    string    `db:"detail"`
	CreatedAt time.Time `db:"created_at"`
}

const (
	AuditMemberConnected    = "member.connected"
	AuditMemberDisconnected = "member.disconnected"
	AuditProjectCreated     = "project.created"
)
