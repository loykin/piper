// Package history holds what every history of a long-running workload
// shares: notebook server runs (notebook_history) and model service
// deployments (service_history). A history row is written when an instance
// ends and is never changed afterwards (retention removes it).
//
// End status rule, the same for both histories: Status is the end status,
// stopped or failed, never a live status. Reason is the failure message for
// failed; for stopped it is empty when a user stop ended the instance,
// ReasonReplaced when a redeploy did and ReasonLost when nobody saw it end.
package history

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
)

// End statuses, the values Record.Status takes. The notebook and serving
// domains' stopped and failed statuses are these values.
const (
	StatusStopped = "stopped"
	StatusFailed  = "failed"
)

// ReasonReplaced is the reason of an instance a redeploy ended.
const ReasonReplaced = "replaced"

// ReasonLost is the reason of an instance on this host that was gone when Piper
// started again: with the host or the container that Piper ran in, or on its own.
const ReasonLost = "ended while Piper was not running"

// Record is the stored part every history row has. The column names are
// the tables' own; the wire names are Entry's.
type Record struct {
	ID        int       `db:"id"`
	ProjectID string    `db:"project_id"`
	Name      string    `db:"name"`
	Status    string    `db:"status"`
	Reason    string    `db:"reason"`
	YAML      string    `db:"yaml"`
	CreatedBy string    `db:"created_by"`
	StartedAt time.Time `db:"deployed_at"`
	EndedAt   time.Time `db:"stopped_at"`
}

// Entry is the API shape of Record: the fields both history responses
// carry under the same names (OpenAPI schema HistoryEntry). Each history
// response embeds it and adds its own fields.
type Entry struct {
	ID        int       `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason"`
	YAML      string    `json:"yaml"`
	CreatedBy string    `json:"created_by,omitempty"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}

// NewEntry builds the API shape of r, its spec YAML as stored.
func NewEntry(r Record) Entry {
	return Entry{
		ID:        r.ID,
		ProjectID: r.ProjectID,
		Name:      r.Name,
		Status:    r.Status,
		Reason:    r.Reason,
		YAML:      r.YAML,
		CreatedBy: r.CreatedBy,
		StartedAt: r.StartedAt,
		EndedAt:   r.EndedAt,
	}
}

// Filter selects history rows. Name matches a substring of the name, case
// insensitive; empty matches all. Limit 0 means no limit; Offset is only
// meaningful when Limit > 0. A count ignores Limit and Offset.
type Filter struct {
	Name   string
	Limit  int
	Offset int
}

// FilterFromRequest reads ?name=, ?limit= and ?offset=, the query of every
// history list endpoint.
func FilterFromRequest(c *gin.Context) Filter {
	limit, offset := httpx.ParseLimitOffset(c)
	return Filter{Name: strings.TrimSpace(c.Query("name")), Limit: limit, Offset: offset}
}
