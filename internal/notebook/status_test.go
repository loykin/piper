package notebook

import (
	"context"
	"testing"

	"github.com/loykin/piper/internal/event"
)

type publishedEvents []event.Event

func (p *publishedEvents) Publish(e event.Event) { *p = append(*p, e) }

// A subscriber matches on Fields alone (an alert rule's condition), so every
// status event carries the status, not only its type.
func TestStatusSink_EventsCarryTheStatus(t *testing.T) {
	for status, eventType := range map[string]string{
		StatusStarting: "notebook.status",
		StatusRunning:  "notebook.running",
		StatusStopped:  "notebook.stopped",
		StatusFailed:   "notebook.failed",
	} {
		repo := newFakeRepo()
		sink := NewStatusSink(repo, newFakeVols())
		var events publishedEvents
		sink.SetEventPublisher(&events)
		_ = repo.Create(t.Context(), &NotebookServer{Name: "nb", Status: "before"})
		if err := sink.Update(t.Context(), "project-a", "nb", StatusReport{Status: status}); err != nil {
			t.Fatal(err)
		}
		if len(events) != 1 || events[0].Type != eventType || events[0].Fields["status"] != status || events[0].Fields["name"] != "nb" {
			t.Errorf("%s: events = %+v", status, events)
		}
	}
}

// A run is recorded in history when it ends — stopped or failed — and only
// once, however many times the end is reported.
func TestStatusSink_RecordsRunWhenItEnds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		report StatusReport
	}{
		{"stopped", StatusReport{Status: StatusStopped}},
		{"failed", StatusReport{Status: StatusFailed, Reason: "exit 1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepo()
			sink := NewStatusSink(repo, newFakeVols())
			ctx := context.Background()
			_ = repo.Create(ctx, &NotebookServer{Name: "nb", Status: StatusRunning, Endpoint: "http://x", Token: "t", PID: 7})

			for i := 0; i < 2; i++ {
				if err := sink.Update(ctx, "project-a", "nb", tc.report); err != nil {
					t.Fatalf("Update #%d: %v", i, err)
				}
			}

			history := repo.historySnapshot()
			if len(history) != 1 {
				t.Fatalf("history = %+v, want exactly one row", history)
			}
			if history[0].Status != tc.report.Status || history[0].Reason != tc.report.Reason {
				t.Fatalf("history row = %+v, want status %q reason %q", history[0], tc.report.Status, tc.report.Reason)
			}
			nb, _ := repo.Get(ctx, "project-a", "nb")
			if nb.Status != tc.report.Status {
				t.Fatalf("notebook = %+v, want ended", nb)
			}
		})
	}
}

// Running and starting reports do not end a run and record nothing.
func TestStatusSink_NonTerminalReportsRecordNothing(t *testing.T) {
	repo := newFakeRepo()
	sink := NewStatusSink(repo, newFakeVols())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb", Status: StatusStarting})

	if err := sink.Update(ctx, "project-a", "nb", StatusReport{Status: StatusRunning, Endpoint: "http://x"}); err != nil {
		t.Fatal(err)
	}
	if history := repo.historySnapshot(); len(history) != 0 {
		t.Fatalf("history = %+v, want none", history)
	}
}

// Stop then the driver's stopped report: one run, recorded once; deleting the
// stopped notebook afterwards records nothing more.
func TestManager_StopThenDeleteRecordsOneRun(t *testing.T) {
	repo := newFakeRepo()
	drv := newFakeDriver()
	m := NewWithStatusSink(repo, newFakeVols(), drv, nil)
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb", Status: StatusRunning})

	if err := m.Stop(ctx, "project-a", "nb"); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateStatus(ctx, "project-a", "nb", StatusReport{Status: StatusStopped}); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "project-a", "nb"); err != nil {
		t.Fatal(err)
	}
	history := repo.historySnapshot()
	if len(history) != 1 || history[0].Status != StatusStopped {
		t.Fatalf("history = %+v, want one stopped run", history)
	}
}

// K8s restarts a crashed notebook container on its own, so the observed status
// goes failed -> starting -> failed within one run. History keeps one row for
// that run, ending in its latest state; deleting it updates the same row.
func TestStatusSink_CrashLoopKeepsOneRowPerRun(t *testing.T) {
	repo := newFakeRepo()
	drv := newFakeDriver()
	m := NewWithStatusSink(repo, newFakeVols(), drv, nil)
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb", Status: StatusStarting})

	for _, r := range []StatusReport{
		{Status: StatusFailed, Reason: "back-off 10s"},
		{Status: StatusStarting},
		{Status: StatusFailed, Reason: "back-off 20s"},
		{Status: StatusStarting},
	} {
		if err := m.UpdateStatus(ctx, "project-a", "nb", r); err != nil {
			t.Fatal(err)
		}
	}
	if history := repo.historySnapshot(); len(history) != 1 || history[0].Reason != "back-off 20s" {
		t.Fatalf("history = %+v, want one row with the latest failure", history)
	}
	drv.onStop = func(name string) {
		_ = m.UpdateStatus(ctx, "project-a", name, StatusReport{Status: StatusStopped})
	}
	if err := m.Delete(ctx, "project-a", "nb"); err != nil {
		t.Fatal(err)
	}
	if history := repo.historySnapshot(); len(history) != 1 || history[0].Status != StatusStopped {
		t.Fatalf("history = %+v, want the run's one row, now stopped", history)
	}
}

// The K8s driver reports what it sees every two seconds.
func TestStatusSink_UnchangedReportWritesNothing(t *testing.T) {
	repo := newFakeRepo()
	sink := NewStatusSink(repo, newFakeVols())
	ctx := context.Background()
	_ = repo.Create(ctx, &NotebookServer{Name: "nb", Status: StatusStarting})
	for range 3 {
		if err := sink.Update(ctx, "project-a", "nb", StatusReport{Status: StatusRunning}); err != nil {
			t.Fatal(err)
		}
	}
	if repo.reports != 1 {
		t.Fatalf("writes = %d, want 1", repo.reports)
	}
}

// A status report writes only what it carries: what the Manager recorded
// after Start (token) and the status stay.
func TestStatusSink_ReportLeavesManagerWrittenColumns(t *testing.T) {
	repo := newFakeRepo()
	vols := newFakeVols()
	m := NewWithStatusSink(repo, vols, newFakeDriver(), nil)
	ctx := context.Background()
	_ = vols.Create(ctx, &NotebookVolume{ProjectID: "project-a", ID: "vol-c", WorkDir: "/old", Status: VolumeStatusBound})
	_ = repo.Create(ctx, &NotebookServer{Name: "nb-c", Status: StatusStarting, VolumeID: "vol-c"})
	if err := repo.SetRuntime(ctx, &NotebookServer{Name: "nb-c", Token: "tok-c", WorkDir: "/data/c"}); err != nil {
		t.Fatal(err)
	}

	if err := m.UpdateStatus(ctx, "project-a", "nb-c", StatusReport{Status: StatusRunning, Endpoint: "http://w:8888"}); err != nil {
		t.Fatal(err)
	}
	nb := requireNotebook(t, repo, "nb-c")
	if nb.Status != StatusRunning || nb.Endpoint != "http://w:8888" || nb.Token != "tok-c" || nb.WorkDir != "/data/c" {
		t.Fatalf("after running report = %+v", nb)
	}

	if err := repo.SetStatus(ctx, "project-a", "nb-c", StatusStarting, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateStatus(ctx, "project-a", "nb-c", StatusReport{WorkDir: "/data/c2", PID: 9}); err != nil {
		t.Fatal(err)
	}
	nb = requireNotebook(t, repo, "nb-c")
	if nb.Status != StatusStarting || nb.PID != 9 || nb.WorkDir != "/data/c2" || nb.Token != "tok-c" {
		t.Fatalf("after field-only report = %+v", nb)
	}
	if v := requireVolume(t, vols, "vol-c"); v.WorkDir != "/data/c2" || v.Status != VolumeStatusBound {
		t.Fatalf("volume = %+v, want work dir /data/c2 and still bound", v)
	}
}
