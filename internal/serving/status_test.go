package serving

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/workloadlog"
)

// reportingDeployDriver reports a status through the sink from inside
// Deploy, as a runtime does when it becomes observable before Deploy returns.
type reportingDeployDriver struct {
	sink   *StatusSink
	report string
	err    error
}

func (d *reportingDeployDriver) ValidateSpec(folderserver.Spec) error { return nil }

func (d *reportingDeployDriver) Deploy(ctx context.Context, spec folderserver.Spec) (folderserver.Placement, error) {
	if d.report != "" {
		if err := d.sink.Update(ctx, spec.ProjectID, spec.Name, d.report, "", "http://model:8000"); err != nil {
			return folderserver.Placement{}, err
		}
	}
	if d.err != nil {
		return folderserver.Placement{}, d.err
	}
	return folderserver.Placement{Endpoint: "http://model:8000"}, nil
}
func (*reportingDeployDriver) Logs(context.Context, folderserver.Server, string, bool, func(workloadlog.Line) error) error {
	return nil
}
func (*reportingDeployDriver) RemoveLog(context.Context, folderserver.Server) error { return nil }
func (*reportingDeployDriver) Stop(context.Context, folderserver.Server) error      { return nil }

func statusTestSpec() ModelService {
	return ModelService{Metadata: manifest.ObjectMeta{Name: "model"}, Spec: ModelServiceSpec{Model: ModelRef{FromUpload: "model"}, Run: ModelServiceRun{Command: []string{"serve"}, Port: 8000}}}
}

func TestStatusReportedDuringDeployIsKept(t *testing.T) {
	repo := newStubServingRepo()
	sink := NewStatusSink(repo)
	manager := NewWithStatusSink(repo, &reportingDeployDriver{sink: sink, report: StatusRunning}, sink)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := manager.deploy(ctx, "project", statusTestSpec(), ResolvedModel{}, ""); err != nil {
		t.Fatal(err)
	}
	rec, err := repo.Get(ctx, "project", "model")
	if err != nil || rec == nil || rec.Status != StatusRunning || rec.Endpoint != "http://model:8000" {
		t.Fatalf("observed running state or runtime fields lost: %+v, %v", rec, err)
	}
}

func TestFailureReportedDuringDeployStaysFailed(t *testing.T) {
	repo := newStubServingRepo()
	sink := NewStatusSink(repo)
	manager := NewWithStatusSink(repo, &reportingDeployDriver{sink: sink, report: StatusFailed}, sink)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := manager.deploy(ctx, "project", statusTestSpec(), ResolvedModel{}, ""); err != nil {
		t.Fatal(err)
	}
	rec, err := repo.Get(ctx, "project", "model")
	if err != nil || rec == nil || rec.Status != StatusFailed {
		t.Fatalf("fast exit not kept as failed: %+v, %v", rec, err)
	}
}

func TestFailedDeployMarksServiceFailed(t *testing.T) {
	repo := newStubServingRepo()
	failure := errors.New("runtime unavailable")
	sink := NewStatusSink(repo)
	manager := NewWithStatusSink(repo, &reportingDeployDriver{sink: sink, err: failure}, sink)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := manager.deploy(ctx, "project", statusTestSpec(), ResolvedModel{}, ""); !errors.Is(err, failure) {
		t.Fatalf("deploy error = %v", err)
	}
	rec, err := repo.Get(ctx, "project", "model")
	if err != nil || rec == nil || rec.Status != StatusFailed {
		t.Fatalf("failed deploy left %+v, %v", rec, err)
	}
}

// A deploy the runtime refuses is a service.status event like a failure the
// runtime reports later, so an alert on failed services sees both.
func TestFailedDeployIsAServiceStatusEvent(t *testing.T) {
	hub := event.NewHub()
	events, cancel := hub.Subscribe()
	defer cancel()
	m := NewWithStatusSink(&stateTestRepo{}, &stateTestDriver{deployErr: errors.New("runtime unavailable")}, nil)
	m.SetEventPublisher(hub)
	svc := ModelService{}
	svc.Metadata.Name = "demo"
	svc.Spec.Model.FromUpload = "model"
	svc.Spec.Run = ModelServiceRun{Command: []string{"serve"}, Port: 8080}
	if err := m.deploy(context.Background(), "project-a", svc, ResolvedModel{}, ""); err == nil {
		t.Fatal("deploy succeeded")
	}
	select {
	case e := <-events:
		if e.Type != "service.status" || e.Fields["name"] != "demo" || e.Fields["status"] != StatusFailed {
			t.Fatalf("event = %+v, want service.status failed", e)
		}
	default:
		t.Fatal("no event")
	}
}
