package serving

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/folderserver"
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

// Update records the state of one deployment; folderserver.ErrNotFound when it is not there.
func (s *StatusSink) Update(ctx context.Context, projectID, name, deployment, status, reason string) error {
	if projectID == "" {
		return fmt.Errorf("serving: project ID is required")
	}
	deployments, err := s.repo.Deployments(ctx, projectID, name)
	if err != nil {
		return fmt.Errorf("serving: get status target: %w", err)
	}
	i := slices.IndexFunc(deployments, func(d *Service) bool { return d.ID == deployment })
	if i < 0 {
		return fmt.Errorf("%w: service %q, deployment %q", folderserver.ErrNotFound, name, deployment)
	}
	svc := deployments[i]
	// A report that changes nothing is not written, because updated_at is when
	// the deployment last changed: the end of one that stopped or failed. Drivers
	// report a state again, on every look or after a server restart. Stopping
	// a failed one cleans up after it; it had ended already.
	changed := status != svc.Status && (status != StatusStopped || svc.Status != StatusFailed)
	switch {
	case status == StatusStopped:
		err = s.repo.End(ctx, svc, reason)
	case changed:
		err = s.repo.SetStatus(ctx, svc, status, reason)
	}
	if err != nil || !changed {
		return err
	}
	s.mu.RLock()
	publisher := s.events
	s.mu.RUnlock()
	if publisher != nil {
		publisher.Publish(event.New(projectID, "service.status", map[string]any{"name": name, "status": status}))
	}
	return nil
}
