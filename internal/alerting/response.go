package alerting

import "time"

// RuleResponse is the API shape of an alert rule, built only by
// NewRuleResponse; handlers never serialize Rule itself.
type RuleResponse struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"project_id"`
	Name            string     `json:"name"`
	Source          Source     `json:"on"`
	EventType       string     `json:"event_type,omitempty"`
	When            string     `json:"when,omitempty"`
	MetricKey       string     `json:"metric_key,omitempty"`
	Condition       string     `json:"condition,omitempty"`
	Notify          []string   `json:"notify"`
	CooldownSeconds *int64     `json:"cooldown_seconds,omitempty"`
	Enabled         bool       `json:"enabled"`
	CreatedBy       string     `json:"created_by,omitempty"`
	LastMatchedAt   *time.Time `json:"last_matched_at,omitempty"`
	LastAttemptedAt *time.Time `json:"last_attempted_at,omitempty"`
	LastSuccessAt   *time.Time `json:"last_success_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastErrorAt     *time.Time `json:"last_error_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// NewRuleResponse builds the API shape of r.
func NewRuleResponse(r *Rule) RuleResponse {
	return RuleResponse{
		ID:              r.ID,
		ProjectID:       r.ProjectID,
		Name:            r.Name,
		Source:          r.Source,
		EventType:       r.EventType,
		When:            r.When,
		MetricKey:       r.MetricKey,
		Condition:       r.Condition,
		Notify:          r.Notify,
		CooldownSeconds: r.CooldownSeconds,
		Enabled:         r.Enabled,
		CreatedBy:       r.CreatedBy,
		LastMatchedAt:   r.LastMatchedAt,
		LastAttemptedAt: r.LastAttemptedAt,
		LastSuccessAt:   r.LastSuccessAt,
		LastError:       r.LastError,
		LastErrorAt:     r.LastErrorAt,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

// NewRuleResponses builds the API shape of each rule; never nil.
func NewRuleResponses(rules []*Rule) []RuleResponse {
	out := make([]RuleResponse, 0, len(rules))
	for _, r := range rules {
		out = append(out, NewRuleResponse(r))
	}
	return out
}
