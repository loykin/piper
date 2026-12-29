package tensorboard

import (
	"context"
	"fmt"

	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/workloadlog"
)

// Source is the resolved folder of one start.
type Source struct {
	RunID  string
	Folder folderserver.Folder
}

// Manager starts, restarts and deletes TensorBoards. The driver runs them and
// reports their states to the StatusSink.
type Manager struct {
	repo   Repository
	driver folderserver.Driver
	status *StatusSink
}

func NewManager(repo Repository, driver folderserver.Driver, status *StatusSink) *Manager {
	return &Manager{repo: repo, driver: driver, status: status}
}

// Validate is the runtime's gate, before a row is written or a folder fetched.
func (m *Manager) Validate(projectID string, spec *Manifest) error {
	return m.driver.ValidateSpec(spec.server(projectID, folderserver.Folder{}))
}

// Start records a new TensorBoard and starts it; ErrExists for a name in use.
func (m *Manager) Start(ctx context.Context, projectID string, spec *Manifest, logs Source, yaml string) (*TensorBoard, error) {
	ref := spec.Spec.Logs.FromArtifact
	tb := &TensorBoard{
		ProjectID: projectID,
		Name:      spec.Metadata.Name,
		RunID:     logs.RunID,
		Artifact:  ref.Step + "/" + ref.Artifact,
		Status:    StatusStarting,
		YAML:      yaml,
	}
	if identity, ok := security.IdentityFromContext(ctx); ok {
		tb.CreatedBy = identity.ID
	}
	// The row comes first: the runtime may report before Deploy returns.
	if err := m.repo.Create(ctx, tb); err != nil {
		return nil, err
	}
	if err := m.deploy(ctx, projectID, spec, logs.Folder); err != nil {
		return nil, err
	}
	return m.repo.Get(ctx, projectID, tb.Name)
}

// Restart ends tb and starts its stored spec again.
func (m *Manager) Restart(ctx context.Context, tb *TensorBoard, spec *Manifest, logs folderserver.Folder) error {
	if err := m.stop(ctx, tb); err != nil {
		return err
	}
	if err := m.status.Update(ctx, tb.ProjectID, tb.Name, StatusStarting, "", ""); err != nil {
		return err
	}
	return m.deploy(ctx, tb.ProjectID, spec, logs)
}

func (m *Manager) deploy(ctx context.Context, projectID string, spec *Manifest, logs folderserver.Folder) error {
	name := spec.Metadata.Name
	placed, err := m.driver.Deploy(ctx, spec.server(projectID, logs))
	if err != nil {
		if setErr := m.status.Update(ctx, projectID, name, StatusFailed, err.Error(), ""); setErr != nil {
			return fmt.Errorf("%w; mark failed: %v", err, setErr)
		}
		return err
	}
	return m.repo.SetPlacement(ctx, projectID, name, placed)
}

// stop ends what runs. A failed one is stopped too: its runtime may have left something.
func (m *Manager) stop(ctx context.Context, tb *TensorBoard) error {
	if tb.Status == StatusStopped {
		return nil
	}
	if err := m.driver.Stop(ctx, tb.server()); err != nil {
		return fmt.Errorf("stop tensorboard: %w", err)
	}
	return nil
}

// Delete stops a TensorBoard and removes its log and its row.
func (m *Manager) Delete(ctx context.Context, projectID, name string) error {
	tb, err := m.repo.Get(ctx, projectID, name)
	if err != nil {
		return err
	}
	if tb == nil {
		return fmt.Errorf("%w: tensorboard %q", folderserver.ErrNotFound, name)
	}
	if err := m.stop(ctx, tb); err != nil {
		return err
	}
	if err := m.driver.RemoveLog(ctx, tb.server()); err != nil {
		return fmt.Errorf("remove log: %w", err)
	}
	return m.repo.Delete(ctx, projectID, name)
}

// Logs reads the log where the runtime keeps it.
func (m *Manager) Logs(ctx context.Context, tb *TensorBoard, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	return m.driver.Logs(ctx, tb.server(), cursor, follow, emit)
}

// StatusSink writes the states: the driver's reports, and the manager's starts.
type StatusSink struct{ repo Repository }

func NewStatusSink(repo Repository) *StatusSink { return &StatusSink{repo: repo} }

// Update records a state. One that changes nothing is not written: drivers report a
// state again, and updated_at is when it last changed. Stopping a failed one cleans up
// after it; it had ended already.
func (s *StatusSink) Update(ctx context.Context, projectID, name, status, reason, endpoint string) error {
	tb, err := s.repo.Get(ctx, projectID, name)
	if err != nil {
		return err
	}
	if tb == nil {
		return fmt.Errorf("%w: tensorboard %q", folderserver.ErrNotFound, name)
	}
	if status == "" {
		status = tb.Status
	}
	if status == tb.Status && (endpoint == "" || endpoint == tb.Endpoint) ||
		status == StatusStopped && tb.Status == StatusFailed {
		return nil
	}
	return s.repo.SetStatus(ctx, projectID, name, status, reason, endpoint)
}
