package alerting

import "time"

type Source string

const (
	SourceEvent  Source = "event"
	SourceMetric Source = "metric"

	DefaultCooldownSeconds int64 = 300
	MinCooldownSeconds     int64 = 10
)

type Rule struct {
	ID         string   `db:"id"`
	ProjectID  string   `db:"project_id"`
	Name       string   `db:"name"`
	Source     Source   `db:"source"`
	EventType  string   `db:"event_type"`
	When       string   `db:"when_expr"`
	MetricKey  string   `db:"metric_key"`
	Condition  string   `db:"condition_expr"`
	Notify     []string `db:"-"`
	NotifyJSON string   `db:"notify_json"`
	// CooldownSeconds is the least time between two notifications of a metric
	// rule, whose condition can match at every recorded point. An event rule
	// has none (nil): each event is one occurrence and is notified.
	CooldownSeconds *int64     `db:"cooldown_seconds"`
	Enabled         bool       `db:"enabled"`
	CreatedBy       string     `db:"created_by"`
	LastMatchedAt   *time.Time `db:"last_matched_at"`
	LastAttemptedAt *time.Time `db:"last_attempted_at"`
	LastSuccessAt   *time.Time `db:"last_success_at"`
	// The latest delivery that failed or was dropped. A later success does
	// not clear it: LastSuccessAt and LastErrorAt say which came last.
	LastError   string     `db:"last_error"`
	LastErrorAt *time.Time `db:"last_error_at"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
}

type CreateRequest struct {
	Name            string   `json:"name"`
	Source          Source   `json:"on"`
	EventType       string   `json:"event_type,omitempty"`
	When            string   `json:"when,omitempty"`
	MetricKey       string   `json:"metric_key,omitempty"`
	Condition       string   `json:"condition,omitempty"`
	Notify          []string `json:"notify"`
	CooldownSeconds *int64   `json:"cooldown_seconds,omitempty"`
	Enabled         *bool    `json:"enabled,omitempty"`
}

type PatchRequest struct {
	Name            *string   `json:"name,omitempty"`
	Source          *Source   `json:"on,omitempty"`
	EventType       *string   `json:"event_type,omitempty"`
	When            *string   `json:"when,omitempty"`
	MetricKey       *string   `json:"metric_key,omitempty"`
	Condition       *string   `json:"condition,omitempty"`
	Notify          *[]string `json:"notify,omitempty"`
	CooldownSeconds *int64    `json:"cooldown_seconds,omitempty"`
	Enabled         *bool     `json:"enabled,omitempty"`
}
