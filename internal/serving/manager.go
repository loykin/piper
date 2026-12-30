package serving

import (
	"context"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/workloadlog"
)

// Manager handles the lifecycle of ModelService deployments.
// It delegates actual process/pod management to its driver.
type Manager struct {
	repo   Repository
	driver folderserver.Driver
	status *StatusSink
	events event.Publisher // nil means no event publishing
}

// SetEventPublisher wires an event publisher so the manager can emit service lifecycle events.
func (m *Manager) SetEventPublisher(p event.Publisher) {
	m.events = p
	m.status.SetEventPublisher(p)
}

// NewWithStatusSink creates a Manager sharing the sink used by runtime
// drivers for observed status updates.
func NewWithStatusSink(repo Repository, driver folderserver.Driver, status *StatusSink) *Manager {
	if status == nil {
		status = NewStatusSink(repo)
	}
	return &Manager{repo: repo, driver: driver, status: status}
}

// deploy writes the service row and starts the runtime. Replace is its only
// caller: it ends and archives any previous deployment first.
func (m *Manager) deploy(ctx context.Context, projectID string, svc ModelService, model ResolvedModel, yamlStr string) error {
	if err := m.Validate(svc); err != nil {
		return err
	}
	if projectID == "" {
		return fmt.Errorf("serving: project ID is required")
	}
	name := svc.Metadata.Name
	svc.Metadata.ProjectID = projectID

	artifactLabel := svc.Spec.Model.Label()

	rec := &Service{
		ProjectID: projectID,
		Name:      name,
		RunID:     model.RunID,
		Artifact:  artifactLabel,
		Status:    StatusStarting,
		YAML:      yamlStr,
	}
	if identity, ok := security.IdentityFromContext(ctx); ok {
		rec.CreatedBy = identity.ID
	}

	// The row exists before the runtime does: a runtime can report status
	// before the driver's Deploy returns (a process that exits at once, a k8s
	// Deployment the observer already lists), and that report needs a row.
	if err := m.repo.Upsert(ctx, rec); err != nil {
		return err
	}
	placed, err := m.driver.Deploy(ctx, svc.server(model.Folder))
	if err != nil {
		// Through the sink, so this failure is a service.status event like a
		// failure the runtime reports.
		if setErr := m.status.Update(ctx, projectID, name, StatusFailed, err.Error(), ""); setErr != nil {
			return fmt.Errorf("%w; mark failed: %v", err, setErr)
		}
		return err
	}
	rec.Endpoint, rec.Namespace = placed.Endpoint, placed.Namespace
	if err := m.repo.SetRuntime(ctx, rec); err != nil {
		return err
	}
	m.emit(projectID, "service.deployed", map[string]any{"name": name, "artifact": artifactLabel})
	return nil
}

// Replace deploys svc and returns its record. An existing deployment of the
// same name is stopped and recorded in history first, with its end status
// (history.ReasonReplaced if it was live), because the new row overwrites it.
// It is the only deploy entry point; callers resolve the model first.
func (m *Manager) Replace(ctx context.Context, projectID string, svc ModelService, model ResolvedModel, yamlStr string) (*Service, error) {
	// Validate before touching the running version: a redeploy the runtime
	// would reject must not stop the service it was meant to replace.
	if err := m.Validate(svc); err != nil {
		return nil, err
	}
	existing, err := m.repo.Get(ctx, projectID, svc.Metadata.Name)
	if err != nil {
		return nil, fmt.Errorf("get existing service: %w", err)
	}
	if existing != nil {
		if err := m.Stop(ctx, projectID, svc.Metadata.Name); err != nil {
			return nil, err
		}
		if err := m.repo.AppendHistory(ctx, endedBy(existing, history.ReasonReplaced)); err != nil {
			return nil, fmt.Errorf("archive previous deployment: %w", err)
		}
	}
	if err := m.deploy(ctx, projectID, svc, model, yamlStr); err != nil {
		return nil, err
	}
	rec, err := m.repo.Get(ctx, projectID, svc.Metadata.Name)
	if err != nil {
		return nil, fmt.Errorf("get deployed service: %w", err)
	}
	if rec == nil {
		return nil, fmt.Errorf("deployed service %q was not persisted", svc.Metadata.Name)
	}
	return rec, nil
}

// endedBy returns svc as it ended: a live deployment (starting, running)
// ends stopped with reason, now; a stopped or failed one keeps its status,
// reason and end (UpdatedAt).
func endedBy(svc *Service, reason string) *Service {
	ended := *svc
	if ended.Status != StatusStopped && ended.Status != StatusFailed {
		ended.Status = StatusStopped
		ended.Reason = reason
		ended.UpdatedAt = time.Now()
	}
	return &ended
}

// Validate rejects a spec before any record or runtime object is touched:
// manifest rules, then the runtime driver's gate (placement.runtime and the
// runtime's own requirements: image, namespace). Callers that do work on the
// spec's behalf before Replace (resolving or downloading the model) call it
// first, so a rejected spec costs nothing and changes nothing.
func (m *Manager) Validate(svc ModelService) error {
	if err := svc.Validate(); err != nil {
		return fmt.Errorf("serving: %w", err)
	}
	if err := m.driver.ValidateSpec(svc.server(folderserver.Folder{})); err != nil {
		return fmt.Errorf("serving: %w", err)
	}
	return nil
}

// Stop terminates a running service. The driver reports the end; if it fails
// the row stays as it was. A failed service is already terminal: Stop cleans
// up whatever runtime object is left, and StatusSink keeps "failed" and its
// reason (adversarial QA 2026-11-18 F13).
func (m *Manager) Stop(ctx context.Context, projectID, name string) error {
	if projectID == "" {
		return fmt.Errorf("serving: project ID is required")
	}
	svc, err := m.repo.Get(ctx, projectID, name)
	if err != nil {
		return fmt.Errorf("get service: %w", err)
	}
	if svc == nil {
		return fmt.Errorf("service %q not found", name)
	}
	if svc.Status == StatusStopped {
		return nil
	}
	if err := m.driver.Stop(ctx, svc.server()); err != nil {
		return fmt.Errorf("stop service: %w", err)
	}
	return nil
}

// IsLost says whether svc ended without a stop and without a failure of its own:
// it went away while Piper was not running (history.ReasonLost).
func (svc *Service) IsLost() bool {
	return svc.Status == StatusStopped && svc.Reason == history.ReasonLost
}

// Fail records why a service that ended cannot run again. One that failed
// already keeps its reason.
func (m *Manager) Fail(ctx context.Context, projectID, name, reason string) error {
	return m.status.Update(ctx, projectID, name, StatusFailed, reason, "")
}

// Logs reads the service's log where its runtime keeps it.
func (m *Manager) Logs(ctx context.Context, svc *Service, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	return m.driver.Logs(ctx, svc.server(), cursor, follow, emit)
}

// Delete stops a running service (if any) and removes its log and record.
func (m *Manager) Delete(ctx context.Context, projectID, name string) error {
	if projectID == "" {
		return fmt.Errorf("serving: project ID is required")
	}
	svc, err := m.repo.Get(ctx, projectID, name)
	if err != nil {
		return fmt.Errorf("serving: get service: %w", err)
	}
	if svc == nil {
		return fmt.Errorf("%w: service %q", folderserver.ErrNotFound, name)
	}
	if svc.Status != StatusStopped {
		if err := m.Stop(ctx, projectID, name); err != nil {
			return fmt.Errorf("serving: stop before delete: %w", err)
		}
	}
	if err := m.driver.RemoveLog(ctx, svc.server()); err != nil {
		return fmt.Errorf("serving: remove log: %w", err)
	}
	if err := m.repo.Delete(ctx, projectID, name); err != nil {
		return fmt.Errorf("serving: delete record: %w", err)
	}
	m.emit(projectID, "service.deleted", map[string]any{"name": name})
	return nil
}

func (m *Manager) emit(projectID, eventType string, fields map[string]any) {
	if m.events != nil {
		m.events.Publish(event.New(projectID, eventType, fields))
	}
}
