package pipelinedispatch

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/proto"
)

func TestBaremetalBackendDispatchesDirectlyAndCancels(t *testing.T) {
	var mu sync.Mutex
	started := map[string]pdriver.Handle{}
	stopped := map[string]bool{}
	waitBlockers := map[string]chan struct{}{}

	driver := &fakeDirectDriver{
		startFn: func(_ context.Context, task *proto.Task, spec pdriver.ExecSpec) (pdriver.Handle, error) {
			mu.Lock()
			defer mu.Unlock()
			h := pdriver.Handle{RuntimeKey: spec.RuntimeKey, RunID: task.RunID, TaskID: task.ID}
			started[spec.RuntimeKey] = h
			waitBlockers[spec.RuntimeKey] = make(chan struct{})
			return h, nil
		},
		waitFn: func(ctx context.Context, handle pdriver.Handle) (pdriver.Exit, error) {
			mu.Lock()
			ch := waitBlockers[handle.RuntimeKey]
			mu.Unlock()
			select {
			case <-ch:
				return pdriver.Exit{}, nil
			case <-ctx.Done():
				return pdriver.Exit{}, ctx.Err()
			}
		},
		stopFn: func(_ context.Context, handle pdriver.Handle) error {
			mu.Lock()
			stopped[handle.RuntimeKey] = true
			ch := waitBlockers[handle.RuntimeKey]
			mu.Unlock()
			if ch != nil {
				close(ch)
			}
			return nil
		},
	}

	backend, err := NewBaremetalBackend(BaremetalBackendConfig{Concurrency: 4, PlanStep: testPlanStep, Driver: driver})
	if err != nil {
		t.Fatal(err)
	}

	task := directRuntimeTask(t, "run-1", manifest.PlacementSpec{Runtime: "baremetal"}, manifest.DriverSpec{})
	if err := backend.Dispatch(context.Background(), task); err != nil {
		t.Fatalf("Dispatch() error = %v", err)
	}
	if !waitUntilTrue(2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(started) == 1
	}) {
		t.Fatal("process was not started")
	}

	if err := backend.CancelRun(context.Background(), "run-1"); err != nil {
		t.Fatalf("CancelRun() error = %v", err)
	}
	if !waitUntilTrue(2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(stopped) == 1
	}) {
		t.Fatal("process was not stopped after cancel")
	}
}

func TestBaremetalBackendRejectsMismatchedRuntime(t *testing.T) {
	tests := []struct {
		name      string
		placement manifest.PlacementSpec
		want      string
	}{
		{name: "other runtime", placement: manifest.PlacementSpec{Runtime: "k8s"}, want: "placement.runtime must be baremetal or empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend, err := NewBaremetalBackend(BaremetalBackendConfig{Concurrency: 4, PlanStep: testPlanStep, Driver: &fakeDirectDriver{}})
			if err != nil {
				t.Fatal(err)
			}
			err = backend.Dispatch(context.Background(), directRuntimeTask(t, "run-2", tt.placement, manifest.DriverSpec{}))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Dispatch() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestBaremetalBackendCancellationTombstoneBlocksLateDispatch(t *testing.T) {
	backend, err := NewBaremetalBackend(BaremetalBackendConfig{Concurrency: 4, PlanStep: testPlanStep, Driver: &fakeDirectDriver{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.CancelRun(context.Background(), "run-3"); err != nil {
		t.Fatal(err)
	}
	err = backend.Dispatch(context.Background(), directRuntimeTask(t, "run-3", manifest.PlacementSpec{Runtime: "baremetal"}, manifest.DriverSpec{}))
	if err == nil || !strings.Contains(err.Error(), "canceled before dispatch") {
		t.Fatalf("Dispatch() error = %v, want cancellation tombstone", err)
	}
}
