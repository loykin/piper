package experimentchart

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Response is the API shape of an experiment's page.
type Response struct {
	Description string    `json:"description,omitempty"`
	Charts      []Chart   `json:"charts,omitzero"`
	Revision    string    `json:"revision"`
	UpdatedBy   string    `json:"updated_by,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// SaveRequest replaces the page. Without charts it shows its default ones.
// Revision is that of the page the caller started from, empty when there was none.
type SaveRequest struct {
	Description string  `json:"description"`
	Charts      []Chart `json:"charts"`
	Revision    string  `json:"revision"`
}

// Service has the rules of reading and saving pages, for people and for agents.
type Service struct{ repo Repository }

// NewService creates a Service.
func NewService(repo Repository) *Service { return &Service{repo: repo} }

func responseOf(b *Board) (*Response, error) {
	var page Page
	if err := json.Unmarshal([]byte(b.PageJSON), &page); err != nil {
		return nil, fmt.Errorf("stored page: %w", err)
	}
	return &Response{Description: page.Description, Charts: page.Charts, Revision: b.Revision, UpdatedBy: b.UpdatedBy, UpdatedAt: b.UpdatedAt}, nil
}

// Get returns nil when nobody put anything on the page.
func (s *Service) Get(ctx context.Context, projectID, experiment string) (*Response, error) {
	b, err := s.repo.Get(ctx, projectID, experiment)
	if err != nil || b == nil {
		return nil, err
	}
	return responseOf(b)
}

// Save replaces the page, unless it is not that of req.Revision any more
// (ErrChanged) or something on it is wrong (ErrInvalid).
func (s *Service) Save(ctx context.Context, projectID, experiment string, req SaveRequest, by string) (*Response, error) {
	page := Page{Description: strings.TrimSpace(req.Description), Charts: req.Charts}
	if err := check(experiment, page); err != nil {
		return nil, err
	}
	for i := range page.Charts {
		if page.Charts[i].Y == nil {
			page.Charts[i].Y = []string{}
		}
	}
	stored, err := json.Marshal(page)
	if err != nil {
		return nil, err
	}
	b := &Board{
		ProjectID: projectID, Experiment: experiment, PageJSON: string(stored),
		Revision: uuid.NewString(), UpdatedBy: by, UpdatedAt: time.Now().UTC(),
	}
	saved, err := s.repo.Save(ctx, req.Revision, b)
	if err != nil {
		return nil, err
	}
	if !saved {
		return nil, ErrChanged
	}
	return responseOf(b)
}
