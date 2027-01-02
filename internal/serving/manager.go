package serving

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/workloadlog"
)

// Manager puts the commands for a service in order and keeps its deployments. The
// newest is what is wanted; how it takes the place of the others is the driver's.
type Manager struct {
	repo   Repository
	driver folderserver.Driver
	status *StatusSink
	events event.Publisher // nil means no event publishing
	turns  turns
}

// ErrNotNewest refuses a command that started from a deployment that somebody has
// replaced or deleted since.
var ErrNotNewest = errors.New("was deleted or deployed again meanwhile")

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

// Deploy adds a deployment of svc, which the driver runs in place of the older ones,
// and returns it. It is the only deploy entry point; callers resolve the model first.
// from is the deployment the caller started from, nil for none: Deploy is ErrNotNewest
// when that is no longer the newest.
func (m *Manager) Deploy(ctx context.Context, projectID string, svc ModelService, model ResolvedModel, yamlStr string, from *Service) (*Service, error) {
	if projectID == "" {
		return nil, fmt.Errorf("serving: project ID is required")
	}
	// A spec the runtime would reject must not touch what it was meant to replace.
	if err := m.Validate(svc); err != nil {
		return nil, err
	}
	name := svc.Metadata.Name
	defer m.turns.take(projectID, name)()

	if from != nil {
		newest, err := Newest(ctx, m.repo, projectID, name)
		if err != nil {
			return nil, fmt.Errorf("get existing service: %w", err)
		}
		if newest == nil || newest.ID != from.ID {
			return nil, fmt.Errorf("service %q %w", name, ErrNotNewest)
		}
	}
	rec := &Service{
		ProjectID: projectID,
		Name:      name,
		ID:        uuid.NewString(),
		RunID:     model.RunID,
		Artifact:  svc.Spec.Model.Label(),
		Status:    StatusStarting,
		YAML:      yamlStr,
	}
	if identity, ok := security.IdentityFromContext(ctx); ok {
		rec.CreatedBy = identity.ID
	}
	// The row exists before the runtime does: a runtime can report status
	// before the driver's Deploy returns (a process that exits at once, a k8s
	// Deployment the observer already lists), and that report needs a row.
	older, err := m.repo.Add(ctx, rec)
	if err != nil {
		return nil, err
	}
	svc.Metadata.ProjectID = projectID
	spec := svc.server(model.Folder)
	spec.Deployment = rec.ID
	placed, err := m.driver.Deploy(ctx, spec, servers(older))
	if err != nil {
		// Through the sink, so this failure is a service.status event like a
		// failure the runtime reports.
		if setErr := m.Fail(ctx, rec, err.Error()); setErr != nil {
			return nil, fmt.Errorf("%w; mark failed: %v", err, setErr)
		}
		return nil, err
	}
	rec.Endpoint, rec.Namespace = placed.Endpoint, placed.Namespace
	if err := m.repo.SetRuntime(ctx, rec); err != nil {
		return nil, err
	}
	m.emit(projectID, "service.deployed", map[string]any{"name": name, "artifact": rec.Artifact})
	return Newest(ctx, m.repo, projectID, name)
}

// servers are the deployments as their driver knows them.
func servers(deployments []*Service) []folderserver.Server {
	out := make([]folderserver.Server, len(deployments))
	for i, d := range deployments {
		out[i] = d.server()
	}
	return out
}

// Validate rejects a spec before any record or runtime object is touched:
// manifest rules, then the runtime driver's gate (placement.runtime and the
// runtime's own requirements: image, namespace). Callers that do work on the
// spec's behalf before Deploy (resolving or downloading the model) call it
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

// Stop ends every deployment of a service. The driver reports their end; if it fails
// the rows stay as they were. One that failed has something left to clean up, and
// keeps "failed" and its reason (StatusSink).
func (m *Manager) Stop(ctx context.Context, projectID, name string) error {
	defer m.turns.take(projectID, name)()
	deployments, err := m.repo.Deployments(ctx, projectID, name)
	if err != nil {
		return fmt.Errorf("get service: %w", err)
	}
	if len(deployments) == 0 {
		return fmt.Errorf("%w: service %q", folderserver.ErrNotFound, name)
	}
	return m.stop(ctx, deployments)
}

func (m *Manager) stop(ctx context.Context, deployments []*Service) error {
	live := slices.DeleteFunc(slices.Clone(deployments), func(d *Service) bool { return d.Status == StatusStopped })
	if len(live) == 0 {
		return nil
	}
	if err := m.driver.Stop(ctx, servers(live)); err != nil {
		return fmt.Errorf("stop service: %w", err)
	}
	return nil
}

// IsLost says whether svc ended without a stop and without a failure of its own:
// it went away while Piper was not running (history.ReasonLost).
func (svc *Service) IsLost() bool {
	return svc.Status == StatusStopped && svc.Reason == history.ReasonLost
}

// Fail records why svc does not run. One that failed already keeps its reason.
func (m *Manager) Fail(ctx context.Context, svc *Service, reason string) error {
	return m.status.Update(ctx, svc.ProjectID, svc.Name, svc.ID, StatusFailed, reason)
}

// Logs reads the service's log where its runtime keeps it.
func (m *Manager) Logs(ctx context.Context, svc *Service, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	return m.driver.Logs(ctx, svc.server(), cursor, follow, emit)
}

// Delete ends every deployment of a service and removes its log and records.
func (m *Manager) Delete(ctx context.Context, projectID, name string) error {
	defer m.turns.take(projectID, name)()
	deployments, err := m.repo.Deployments(ctx, projectID, name)
	if err != nil {
		return fmt.Errorf("serving: get service: %w", err)
	}
	if len(deployments) == 0 {
		return fmt.Errorf("%w: service %q", folderserver.ErrNotFound, name)
	}
	if err := m.stop(ctx, deployments); err != nil {
		return fmt.Errorf("serving: delete: %w", err)
	}
	if err := m.driver.RemoveLog(ctx, deployments[0].server()); err != nil {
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
