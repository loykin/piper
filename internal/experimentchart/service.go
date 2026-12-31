package experimentchart

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Response is the API shape of an experiment's arranged charts.
type Response struct {
	Charts    []Chart   `json:"charts"`
	Revision  string    `json:"revision"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SaveRequest replaces the charts. Revision is that of the charts the caller
// started from, empty when there were none.
type SaveRequest struct {
	Charts   []Chart `json:"charts" binding:"required"`
	Revision string  `json:"revision"`
}

// Service has the rules of reading and saving charts, for the page and for agents.
type Service struct{ repo Repository }

// NewService creates a Service.
func NewService(repo Repository) *Service { return &Service{repo: repo} }

func responseOf(b *Board) (*Response, error) {
	charts := []Chart{}
	if err := json.Unmarshal([]byte(b.ChartsJSON), &charts); err != nil {
		return nil, fmt.Errorf("stored charts: %w", err)
	}
	return &Response{Charts: charts, Revision: b.Revision, UpdatedBy: b.UpdatedBy, UpdatedAt: b.UpdatedAt}, nil
}

// Get returns nil when nobody arranged the charts.
func (s *Service) Get(ctx context.Context, projectID, experiment string) (*Response, error) {
	b, err := s.repo.Get(ctx, projectID, experiment)
	if err != nil || b == nil {
		return nil, err
	}
	return responseOf(b)
}

// Save replaces the charts, unless they are not those of req.Revision any more
// (ErrChanged) or one is wrong (ErrInvalid).
func (s *Service) Save(ctx context.Context, projectID, experiment string, req SaveRequest, by string) (*Response, error) {
	if err := check(experiment, req.Charts); err != nil {
		return nil, err
	}
	for i := range req.Charts {
		if req.Charts[i].Y == nil {
			req.Charts[i].Y = []string{}
		}
	}
	charts, err := json.Marshal(req.Charts)
	if err != nil {
		return nil, err
	}
	b := &Board{
		ProjectID: projectID, Experiment: experiment, ChartsJSON: string(charts),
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

// Reset goes back to the page's default charts, and says whether there were others.
func (s *Service) Reset(ctx context.Context, projectID, experiment string) (bool, error) {
	return s.repo.Delete(ctx, projectID, experiment)
}
