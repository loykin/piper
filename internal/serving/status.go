package serving

import (
	"context"
	"fmt"
	"sync"

	"github.com/loykin/piper/internal/event"
)

// StatusSink persists backend-observed service state independently from the
// lifecycle Manager. Runtime drivers report here, which avoids a
// driver-to-manager callback cycle in the composition root.
type StatusSink struct {
	repo   Repository
	mu     sync.RWMutex
	events event.Publisher
}

func NewStatusSink(repo Repository) *StatusSink { return &StatusSink{repo: repo} }

func (s *StatusSink) SetEventPublisher(p event.Publisher) {
	s.mu.Lock()
	s.events = p
	s.mu.Unlock()
}

func (s *StatusSink) Update(ctx context.Context, projectID, name, status, reason, endpoint string) error {
	if projectID == "" {
		return fmt.Errorf("serving: project ID is required")
	}
	svc, err := s.repo.Get(ctx, projectID, name)
	if err != nil {
		return fmt.Errorf("serving: get status target: %w", err)
	}
	if svc == nil {
		return fmt.Errorf("%w: service %q", ErrNotFound, name)
	}
	previousStatus := svc.Status
	if status == "" {
		status = previousStatus
	}
	// A report that changes nothing is not written, because updated_at is when
	// the service last changed: the end of one that stopped or failed. Drivers
	// report a service's state again after a server restart.
	if status == svc.Status && reason == svc.Reason && (endpoint == "" || endpoint == svc.Endpoint) {
		ended := status == StatusStopped || status == StatusFailed
		if !ended || (svc.Endpoint == "" && svc.PID == 0) {
			return nil
		}
	}
	if err := s.repo.SetStatusEndpoint(ctx, projectID, name, status, reason, endpoint); err != nil {
		return err
	}
	if status == previousStatus {
		return nil
	}
	s.mu.RLock()
	publisher := s.events
	s.mu.RUnlock()
	if publisher != nil {
		publisher.Publish(event.New(projectID, "service.status", map[string]any{"name": name, "status": status}))
	}
	return nil
}
