package serving

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/project"
)

type stateTestRepo struct {
	service *Service
	history []*Service
	// statusWrites lists every status SetStatus wrote, in order.
	statusWrites []string
}

func (r *stateTestRepo) Create(_ context.Context, svc *Service) error {
	r.service = cloneService(svc)
	return nil
}
func (r *stateTestRepo) Get(_ context.Context, _, name string) (*Service, error) {
	if r.service == nil || r.service.Name != name {
		return nil, nil
	}
	return cloneService(r.service), nil
}
func (r *stateTestRepo) Update(_ context.Context, svc *Service) error {
	r.service = cloneService(svc)
	return nil
}
func (r *stateTestRepo) Upsert(_ context.Context, svc *Service) error {
	r.service = cloneService(svc)
	return nil
}
func (r *stateTestRepo) SetStatus(_ context.Context, _, name, status, reason string) error {
	r.statusWrites = append(r.statusWrites, status)
	if r.service != nil && r.service.Name == name {
		r.service.Status = status
		r.service.Reason = reason
	}
	return nil
}
func (r *stateTestRepo) SetStatusEndpoint(_ context.Context, _, name, status, reason, endpoint string) error {
	if r.service != nil && r.service.Name == name {
		r.service.Status = status
		r.service.Reason = reason
		if status == StatusStopped || status == StatusFailed {
			r.service.Endpoint = ""
			r.service.PID = 0
		} else if endpoint != "" {
			r.service.Endpoint = endpoint
		}
	}
	return nil
}
func (r *stateTestRepo) SetRuntime(_ context.Context, svc *Service) error {
	if r.service != nil && r.service.Name == svc.Name {
		if r.service.Status != StatusStopped && r.service.Status != StatusFailed {
			r.service.Endpoint, r.service.PID = svc.Endpoint, svc.PID
		}
		r.service.Namespace = svc.Namespace
	}
	return nil
}
func (r *stateTestRepo) List(context.Context, string, int, int) ([]*Service, error) {
	if r.service == nil {
		return nil, nil
	}
	return []*Service{cloneService(r.service)}, nil
}
func (r *stateTestRepo) Count(context.Context, string) (int, error) {
	if r.service == nil {
		return 0, nil
	}
	return 1, nil
}
func (r *stateTestRepo) Delete(context.Context, string, string) error { r.service = nil; return nil }
func (r *stateTestRepo) AppendHistory(_ context.Context, svc *Service) error {
	r.history = append(r.history, cloneService(svc))
	return nil
}
func (r *stateTestRepo) ListHistory(context.Context, string, history.Filter) ([]*ServiceHistory, error) {
	return nil, nil
}
func (r *stateTestRepo) CountHistory(context.Context, string, history.Filter) (int, error) {
	return 0, nil
}
func (r *stateTestRepo) PurgeHistoryBefore(context.Context, time.Time) (int64, error) {
	return 0, nil
}

type stateTestDriver struct {
	stopErr     error
	validateErr error
	deployRec   *Service
	deploySpec  ModelService
}

func (d *stateTestDriver) ValidateSpec(ModelService) error { return d.validateErr }

func (d *stateTestDriver) Deploy(_ context.Context, svc ModelService, _ ResolvedModel, _ string) (*Service, error) {
	d.deploySpec = svc
	if d.deployRec != nil {
		return cloneService(d.deployRec), nil
	}
	return nil, errors.New("not implemented")
}
func (d *stateTestDriver) Stop(context.Context, *Service) error { return d.stopErr }
func (d *stateTestDriver) Restart(_ context.Context, _ ModelService, _ ResolvedModel, _ string) error {
	return errors.New("not implemented")
}

// Stop calls the driver first and writes status only after it succeeds,
// so a driver failure leaves the row as it was: no write, nothing restored.
func TestManagerStopDriverFailureLeavesStatusUnchanged(t *testing.T) {
	repo := &stateTestRepo{service: &Service{Name: "demo", Status: StatusRunning, Reason: ""}}
	stopErr := errors.New("worker unavailable")
	m := NewWithStatusSink(repo, &stateTestDriver{stopErr: stopErr}, nil)

	if err := m.Stop(context.Background(), "project-a", "demo"); !errors.Is(err, stopErr) {
		t.Fatalf("Stop() error = %v, want %v", err, stopErr)
	}
	if repo.service.Status != StatusRunning || len(repo.statusWrites) != 0 {
		t.Fatalf("status = %q, writes = %v; want %q and no write", repo.service.Status, repo.statusWrites, StatusRunning)
	}
}

// TestManagerStopRecordsStoppedOnSuccess: a successful Stop writes the
// terminal "stopped" once, so a caller that deletes the service right after
// Stop (the UI's delete flow) archives a terminal status in history.
func TestManagerStopRecordsStoppedOnSuccess(t *testing.T) {
	repo := &stateTestRepo{service: &Service{Name: "demo", Status: StatusRunning}}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)

	if err := m.Stop(context.Background(), "project-a", "demo"); err != nil {
		t.Fatalf("Stop() error: %v", err)
	}
	if repo.service.Status != StatusStopped || len(repo.statusWrites) != 1 {
		t.Fatalf("status = %q, writes = %v; want one write of %q", repo.service.Status, repo.statusWrites, StatusStopped)
	}
}

func TestManagerReplaceDoesNotDeployWhenStopFails(t *testing.T) {
	stopErr := errors.New("runtime unavailable")
	repo := &stateTestRepo{service: &Service{Name: "demo", Status: StatusRunning}}
	driver := &stateTestDriver{stopErr: stopErr, deployRec: &Service{Name: "demo"}}
	m := NewWithStatusSink(repo, driver, nil)
	spec := ModelService{}
	spec.Metadata.Name = "demo"
	spec.Spec.Model.FromUpload = "model"
	spec.Spec.Run = ModelServiceRun{Command: []string{"serve"}, Port: 8080}

	if _, err := m.Replace(context.Background(), "project-a", spec, ResolvedModel{}, "yaml"); !errors.Is(err, stopErr) {
		t.Fatalf("Replace() error = %v, want %v", err, stopErr)
	}
	if driver.deploySpec.Metadata.Name != "" {
		t.Fatal("Replace() deployed after stop failure")
	}
}

func TestManagerDeployPersistsResolvedRunMetadata(t *testing.T) {
	repo := &stateTestRepo{}
	driver := &stateTestDriver{deployRec: &Service{
		Name:   "demo",
		Status: StatusStarting,
	}}
	m := NewWithStatusSink(repo, driver, nil)
	spec := ModelService{}
	spec.Metadata.Name = "demo"
	spec.Spec.Model.FromUpload = "model"
	spec.Spec.Run = ModelServiceRun{Command: []string{"serve"}, Port: 8080}

	ctx := project.WithContext(context.Background(), project.Context{ID: "project-a"})
	if err := m.deploy(ctx, "project-a", spec, ResolvedModel{RunID: "run-1"}, "service-yaml"); err != nil {
		t.Fatalf("Deploy() error: %v", err)
	}
	if driver.deploySpec.Metadata.ProjectID != "project-a" {
		t.Fatalf("driver project ID = %q, want project-a", driver.deploySpec.Metadata.ProjectID)
	}
	if repo.service.ProjectID != "project-a" {
		t.Fatalf("stored project ID = %q, want project-a", repo.service.ProjectID)
	}
	if repo.service.RunID != "run-1" {
		t.Fatalf("run ID = %q, want run-1", repo.service.RunID)
	}
	if repo.service.YAML != "service-yaml" {
		t.Fatalf("YAML = %q, want service-yaml", repo.service.YAML)
	}
}

// The runtime driver's gate (here: a placement on another runtime) runs
// before Deploy reaches the driver or the repository.
func TestManagerDeployRejectsSpecTheDriverRejects(t *testing.T) {
	repo := &stateTestRepo{}
	driver := &stateTestDriver{deployRec: &Service{Name: "demo"}, validateErr: errors.New(`placement.runtime must be "docker" or empty`)}
	m := NewWithStatusSink(repo, driver, nil)
	spec := ModelService{}
	spec.Metadata.Name = "demo"
	spec.Spec.Model.FromUpload = "model"
	spec.Spec.Run = ModelServiceRun{Command: []string{"serve"}, Port: 8080}
	spec.Spec.Driver.Placement = manifest.PlacementSpec{Runtime: "k8s"}
	spec.Spec.Driver.K8s = &manifest.DriverK8sSpec{Image: "serving:test", Namespace: "serving"}

	if err := m.deploy(context.Background(), "project-a", spec, ResolvedModel{}, "yaml"); err == nil {
		t.Fatal("Deploy() accepted a manifest for another runtime")
	}
	if driver.deploySpec.Metadata.Name != "" || repo.service != nil {
		t.Fatal("runtime mismatch reached driver or persistence")
	}
}

func TestManagerUpdateStatusPreservesDeploymentMetadata(t *testing.T) {
	repo := &stateTestRepo{service: &Service{
		Name:     "demo",
		RunID:    "run-1",
		YAML:     "service-yaml",
		Status:   StatusStarting,
		Endpoint: "http://old",
		PID:      42,
	}}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)

	if err := m.UpdateStatus(context.Background(), "project-a", "demo", StatusStopped, "", ""); err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}
	if repo.service.RunID != "run-1" || repo.service.YAML != "service-yaml" {
		t.Fatalf("deployment metadata changed: run=%q yaml=%q", repo.service.RunID, repo.service.YAML)
	}
	if repo.service.Endpoint != "" || repo.service.PID != 0 {
		t.Fatalf("terminal runtime state not cleared: endpoint=%q pid=%d", repo.service.Endpoint, repo.service.PID)
	}
}

func TestManagerStatusOnlySyncPreservesEndpoint(t *testing.T) {
	repo := &stateTestRepo{service: &Service{
		Name:     "demo",
		Status:   StatusStarting,
		Endpoint: "http://worker:8080",
	}}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)

	if err := m.UpdateStatus(context.Background(), "project-a", "demo", StatusRunning, "", ""); err != nil {
		t.Fatalf("UpdateStatus() error: %v", err)
	}
	if repo.service.Endpoint != "http://worker:8080" {
		t.Fatalf("endpoint = %q, want preserved endpoint", repo.service.Endpoint)
	}
}

// A redeploy records the deployment it replaces with an end status: a live
// one as stopped/replaced, a failed one as failed with its reason. A first
// deploy records nothing.
func TestManagerReplaceArchivesEndedDeployment(t *testing.T) {
	spec := ModelService{}
	spec.Metadata.Name = "demo"
	spec.Spec.Model.FromUpload = "model-v2"
	spec.Spec.Run = ModelServiceRun{Command: []string{"serve"}, Port: 8080}

	failedAt := time.Now().Add(-24 * time.Hour)
	for _, tc := range []struct {
		status, reason         string
		wantStatus, wantReason string
	}{
		{StatusRunning, "", StatusStopped, history.ReasonReplaced},
		{StatusStarting, "", StatusStopped, history.ReasonReplaced},
		{StatusFailed, "exit 1", StatusFailed, "exit 1"},
		{StatusStopped, "", StatusStopped, ""},
	} {
		repo := &stateTestRepo{service: &Service{
			Name:     "demo",
			Status:   tc.status,
			Reason:   tc.reason,
			Artifact: "step-a/model-v1",
			RunID:    "run-1",

			UpdatedAt: failedAt,
		}}
		m := NewWithStatusSink(repo, &stateTestDriver{deployRec: &Service{Name: "demo", Status: StatusStarting}}, nil)
		if _, err := m.Replace(context.Background(), "project-a", spec, ResolvedModel{RunID: "run-2"}, "yaml-v2"); err != nil {
			t.Fatalf("%s: Replace() error: %v", tc.status, err)
		}
		if len(repo.history) != 1 {
			t.Fatalf("%s: history len = %d, want 1", tc.status, len(repo.history))
		}
		got := repo.history[0]
		if got.RunID != "run-1" || got.Artifact != "step-a/model-v1" {
			t.Fatalf("%s: archived history = %+v, want the pre-deploy v1 record", tc.status, got)
		}
		if got.Status != tc.wantStatus || got.Reason != tc.wantReason {
			t.Fatalf("%s: archived status/reason = %q/%q, want %q/%q", tc.status, got.Status, got.Reason, tc.wantStatus, tc.wantReason)
		}
		// One that had already ended keeps its end; a live one ends now.
		if tc.status == tc.wantStatus {
			if !got.UpdatedAt.Equal(failedAt) {
				t.Fatalf("%s: archived end = %v, want %v", tc.status, got.UpdatedAt, failedAt)
			}
		} else if time.Since(got.UpdatedAt) > time.Minute {
			t.Fatalf("%s: archived end = %v, want now", tc.status, got.UpdatedAt)
		}
		// The live row now reflects v2, not the archived v1.
		if repo.service.RunID != "run-2" {
			t.Fatalf("%s: current run ID = %q, want run-2", tc.status, repo.service.RunID)
		}
	}

	repo := &stateTestRepo{}
	m := NewWithStatusSink(repo, &stateTestDriver{deployRec: &Service{Name: "demo", Status: StatusStarting}}, nil)
	if _, err := m.Replace(context.Background(), "project-a", spec, ResolvedModel{RunID: "run-1"}, "yaml-v1"); err != nil {
		t.Fatalf("Replace() error: %v", err)
	}
	if len(repo.history) != 0 {
		t.Fatalf("history len = %d, want 0 on first deploy", len(repo.history))
	}
}

func TestManagerDeleteStopsRunningServiceThenDeletes(t *testing.T) {
	repo := &stateTestRepo{service: &Service{Name: "demo", Status: StatusRunning}}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)

	if err := m.Delete(context.Background(), "project-a", "demo"); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	if repo.service != nil {
		t.Fatalf("service = %+v, want deleted", repo.service)
	}
}

func TestManagerDeleteSkipsStopWhenAlreadyStopped(t *testing.T) {
	repo := &stateTestRepo{service: &Service{Name: "demo", Status: StatusStopped}}
	driver := &stateTestDriver{}
	m := NewWithStatusSink(repo, driver, nil)

	if err := m.Delete(context.Background(), "project-a", "demo"); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	if repo.service != nil {
		t.Fatalf("service = %+v, want deleted", repo.service)
	}
}

func TestManagerDeleteNotFound(t *testing.T) {
	repo := &stateTestRepo{}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)

	err := m.Delete(context.Background(), "project-a", "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete() error = %v, want ErrNotFound", err)
	}
}

func TestManagerDeletePropagatesStopFailureAndKeepsRecord(t *testing.T) {
	stopErr := errors.New("driver unavailable")
	repo := &stateTestRepo{service: &Service{Name: "demo", Status: StatusRunning}}
	m := NewWithStatusSink(repo, &stateTestDriver{stopErr: stopErr}, nil)

	if err := m.Delete(context.Background(), "project-a", "demo"); !errors.Is(err, stopErr) {
		t.Fatalf("Delete() error = %v, want %v", err, stopErr)
	}
	got, err := repo.Get(context.Background(), "project-a", "demo")
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if got == nil {
		t.Fatal("service was deleted despite stop failure")
	}
}

func cloneService(svc *Service) *Service {
	if svc == nil {
		return nil
	}
	cp := *svc
	return &cp
}

// Regression test for adversarial QA 2026-11-18 F13: stopping (and then
// deleting) a service that already failed must not rewrite it as "stopped",
// or its history row reads like an ordinary stop.
func TestManagerStopKeepsFailedStatusAndReason(t *testing.T) {
	repo := &stateTestRepo{service: &Service{ProjectID: "project-a", Name: "demo", Status: StatusFailed, Reason: "exited; last output: command not found"}}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)
	if err := m.Stop(context.Background(), "project-a", "demo"); err != nil {
		t.Fatalf("Stop() error: %v", err)
	}
	if repo.service.Status != StatusFailed || repo.service.Reason != "exited; last output: command not found" {
		t.Fatalf("after Stop: status=%q reason=%q, want failed with its reason", repo.service.Status, repo.service.Reason)
	}
}

// F12: a runtime report's reason is stored with the status it explains and
// cleared by the next status.
func TestManagerUpdateStatusStoresReason(t *testing.T) {
	repo := &stateTestRepo{service: &Service{ProjectID: "project-a", Name: "demo", Status: StatusStarting}}
	m := NewWithStatusSink(repo, &stateTestDriver{}, nil)
	if err := m.UpdateStatus(context.Background(), "project-a", "demo", StatusFailed, "health check / did not succeed within 30s", ""); err != nil {
		t.Fatal(err)
	}
	if repo.service.Reason != "health check / did not succeed within 30s" {
		t.Fatalf("reason = %q", repo.service.Reason)
	}
	if err := m.UpdateStatus(context.Background(), "project-a", "demo", StatusRunning, "", "http://x"); err != nil {
		t.Fatal(err)
	}
	if repo.service.Reason != "" {
		t.Fatalf("reason after running = %q, want cleared", repo.service.Reason)
	}
}

// Adversarial QA 2026-11-18 F23: a spec the installation's runtime cannot
// start (docker without an image) is rejected before any record is written,
// and a rejected redeploy leaves the running version alone.
func TestManagerReplaceRejectsSpecBeforeTouchingRunningService(t *testing.T) {
	repo := &stateTestRepo{service: &Service{ProjectID: "project-a", Name: "demo", Status: StatusRunning, Endpoint: "http://x"}}
	noImage := errors.New("driver.docker.image is required")
	m := NewWithStatusSink(repo, &stateTestDriver{stopErr: errors.New("stop must not be called"), validateErr: noImage}, nil)
	spec := ModelService{
		TypeMeta: manifest.TypeMeta{APIVersion: "piper/v1", Kind: "ModelService"},
		Metadata: manifest.ObjectMeta{Name: "demo"},
		Spec: ModelServiceSpec{
			Model: ModelRef{FromUpload: "model"},
			Run:   ModelServiceRun{Command: []string{"serve"}, Port: 8000},
		},
	}
	if _, err := m.Replace(context.Background(), "project-a", spec, ResolvedModel{}, ""); err == nil {
		t.Fatal("Replace accepted a docker spec without an image")
	}
	if repo.service.Status != StatusRunning || repo.service.Endpoint != "http://x" {
		t.Fatalf("running service changed by a rejected redeploy: %+v", repo.service)
	}

	empty := &stateTestRepo{}
	m = NewWithStatusSink(empty, &stateTestDriver{validateErr: noImage}, nil)
	if _, err := m.Replace(context.Background(), "project-a", spec, ResolvedModel{}, ""); err == nil {
		t.Fatal("Replace accepted a docker spec without an image")
	}
	if empty.service != nil {
		t.Fatalf("a rejected spec left a record: %+v", empty.service)
	}
}
