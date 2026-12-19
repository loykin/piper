package credential

import "time"

// Response is the API shape of a credential: its metadata and the names of
// its keys, never a value. It is built only by NewResponse; handlers never
// serialize Metadata itself.
type Response struct {
	Name            string     `json:"name"`
	Kind            Kind       `json:"kind"`
	Endpoint        string     `json:"endpoint,omitempty"`
	Keys            []string   `json:"keys,omitempty"`
	Disabled        bool       `json:"disabled"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	LastTestedAt    *time.Time `json:"last_tested_at,omitempty"`
	LastTestOK      *bool      `json:"last_test_ok,omitempty"`
	LastTestMessage string     `json:"last_test_message"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// NewResponse builds the API shape of m.
func NewResponse(m *Metadata) Response {
	return Response{
		Name:            m.Name,
		Kind:            m.Kind,
		Endpoint:        m.Endpoint,
		Keys:            m.Keys,
		Disabled:        m.Disabled,
		LastUsedAt:      m.LastUsedAt,
		LastTestedAt:    m.LastTestedAt,
		LastTestOK:      m.LastTestOK,
		LastTestMessage: m.LastTestMessage,
		CreatedAt:       m.CreatedAt,
		UpdatedAt:       m.UpdatedAt,
	}
}

// NewResponses builds the API shape of each credential; never nil.
func NewResponses(items []*Metadata) []Response {
	out := make([]Response, 0, len(items))
	for _, m := range items {
		out = append(out, NewResponse(m))
	}
	return out
}
