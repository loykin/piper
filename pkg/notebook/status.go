package notebook

import (
	"context"
	"fmt"
	"sync"

	"github.com/loykin/piper/internal/event"
)

// StatusSink persists runtime-observed notebook state independently from the
// lifecycle Manager, avoiding a runtime-driver-to-manager callback cycle.
type StatusSink struct {
	repo   Repository
	vols   VolumeRepository
	mu     sync.RWMutex
	events event.Publisher
}

func NewStatusSink(repo Repository, vols VolumeRepository) *StatusSink {
	return &StatusSink{repo: repo, vols: vols}
}

func (s *StatusSink) SetEventPublisher(p event.Publisher) {
	s.mu.Lock()
	s.events = p
	s.mu.Unlock()
}

// StatusReport is what a runtime driver observed about a notebook. Empty
// fields leave the record unchanged, except Reason: it always travels with a
// non-empty Status, so a recovered notebook doesn't keep an old failure.
type StatusReport struct {
	Status   string
	Reason   string
	Endpoint string
	WorkDir  string
	Token    string
	PID      int
	Env      string
}

func (s *StatusSink) Update(ctx context.Context, projectID, runtimeID, name string, r StatusReport) error {
	if projectID == "" {
		return fmt.Errorf("notebook: project ID is required")
	}
	// A stopped/failed report ends the run: FinishRun alone writes it (status,
	// reason, cleared connection fields) and records the run in history once.
	// The only other field such a report carries, the work dir, was stored
	// when the run started.
	if r.Status == StatusStopped || r.Status == StatusFailed {
		nb, err := s.repo.Get(ctx, projectID, name)
		if err != nil {
			return fmt.Errorf("notebook: get status target: %w", err)
		}
		if nb == nil {
			return fmt.Errorf("%w: notebook %q", ErrNotFound, name)
		}
		if runtimeID != "" && nb.RuntimeID != "" && nb.RuntimeID != runtimeID {
			return fmt.Errorf("%w: notebook %q owned by runtime %q, update from %q rejected", ErrRuntimeMismatch, name, nb.RuntimeID, runtimeID)
		}
		finished, err := s.repo.FinishRun(ctx, projectID, name, r.Status, r.Reason)
		if err != nil {
			return fmt.Errorf("notebook: finish run: %w", err)
		}
		if finished {
			s.publish(projectID, name, r)
		}
		return nil
	}
	// Every other report writes only the columns it carries, so what the
	// Manager wrote meanwhile (runtime_id, token, a stopping status) stays.
	previousStatus, volumeID, err := s.repo.ApplyStatusReport(ctx, projectID, name, runtimeID, r)
	if err != nil {
		return fmt.Errorf("notebook: apply status report: %w", err)
	}
	if r.WorkDir != "" && volumeID != "" {
		_ = s.vols.SetWorkDir(ctx, projectID, volumeID, r.WorkDir)
	}
	if r.Status == "" || r.Status == previousStatus {
		return nil
	}
	s.publish(projectID, name, r)
	return nil
}

func (s *StatusSink) publish(projectID, name string, r StatusReport) {
	eventType := "notebook.status"
	fields := map[string]any{"name": name, "status": r.Status}
	switch r.Status {
	case StatusRunning:
		eventType = "notebook.running"
		fields = map[string]any{"name": name}
	case StatusStopped:
		eventType = "notebook.stopped"
		fields = map[string]any{"name": name}
	case StatusFailed:
		eventType = "notebook.failed"
		fields = map[string]any{"name": name, "error": r.Reason}
	}
	s.mu.RLock()
	publisher := s.events
	s.mu.RUnlock()
	if publisher != nil {
		publisher.Publish(event.New(projectID, eventType, fields))
	}
}
