package notebook

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/loykin/piper/internal/event"
)

// reportThenFailDriver reports the failure itself before Start returns it,
// as a runtime whose process exits at once does.
type reportThenFailDriver struct {
	*fakeDriver
	report func()
}

func (d *reportThenFailDriver) Start(ctx context.Context, nb Notebook, vol *NotebookVolume, yamlStr string) (*NotebookServer, error) {
	d.report()
	return d.fakeDriver.Start(ctx, nb, vol, yamlStr)
}

func failedEvents(events <-chan event.Event) int {
	n := 0
	for {
		select {
		case e := <-events:
			if e.Type == "notebook.failed" {
				n++
			}
		case <-time.After(150 * time.Millisecond):
			return n
		}
	}
}

// A start that fails is one notebook.failed event, whoever saw it: the
// Manager, or the driver and the Manager both, on create and on restart.
func TestFailedStartIsOneEvent(t *testing.T) {
	ctx := context.Background()
	for name, driverReports := range map[string]bool{"manager only": false, "driver too": true} {
		t.Run(name, func(t *testing.T) {
			hub := event.NewHub()
			events, cancel := hub.Subscribe()
			defer cancel()
			fake := newFakeDriver()
			fake.provisionWork = func(vol *NotebookVolume) { vol.WorkDir = "/work/nb" }
			fake.startErr = errors.New("no runtime")
			drv := &reportThenFailDriver{fakeDriver: fake, report: func() {}}
			m := NewWithStatusSink(newFakeRepo(), newFakeVols(), drv, nil)
			m.SetEventPublisher(hub)
			if driverReports {
				drv.report = func() {
					_ = m.UpdateStatus(ctx, "project-a", "nb", StatusReport{Status: StatusFailed, Reason: "exited"})
				}
			}

			spec := Notebook{}
			spec.Metadata.Name = "nb"
			if _, err := m.Create(ctx, "project-a", spec, ""); err != nil {
				t.Fatal(err)
			}
			if n := failedEvents(events); n != 1 {
				t.Fatalf("create: %d notebook.failed events, want 1", n)
			}
			// The failed create removed its volume; the work directory stays.
			if err := m.repo.SetRuntime(ctx, &NotebookServer{ProjectID: "project-a", Name: "nb", WorkDir: "/work/nb"}); err != nil {
				t.Fatal(err)
			}
			if err := m.Restart(ctx, "project-a", "nb"); err != nil {
				t.Fatal(err)
			}
			if n := failedEvents(events); n != 1 {
				t.Fatalf("restart: %d notebook.failed events, want 1", n)
			}
		})
	}
}
