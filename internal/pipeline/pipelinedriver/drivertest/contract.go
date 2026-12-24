// Package drivertest provides a reusable contract test suite for pipeline driver.Driver
// implementations. Import this package from each driver's _test.go and call RunContract
// so every backend is verified against the same behavioral contract.
package drivertest

import (
	"context"
	"testing"
	"time"

	pipelinedriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/proto"
)

// RunContract verifies the core behavioral contract every pipeline driver.Driver must satisfy.
// newDriver is called once per sub-test to give each case a clean instance.
//
// Note: Stop is not covered here because pipeline handles are always obtained from Start or
// Recover — calling Stop with a zero-value Handle is not a valid usage pattern.
func RunContract(t *testing.T, newDriver func() pipelinedriver.Driver) {
	t.Helper()

	t.Run("Recover/gone_unit_fails_the_step", func(t *testing.T) {
		drv := newDriver()
		task := &proto.Task{ProjectID: "project-a", ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 2}
		handle, err := drv.Recover(context.Background(), task, "key")
		if err != nil {
			t.Fatalf("Recover: %v", err)
		}
		if handle != pipelinedriver.TaskHandle(task, "key") {
			t.Fatalf("handle = %+v", handle)
		}
		exit, err := MustWait(t, context.Background(), drv, handle, 5*time.Second)
		if err != nil || exit.InfraFailure == nil {
			t.Fatalf("Wait = %+v, %v, want an infra failure", exit, err)
		}
	})
}

// MustWait calls drv.Wait and fails the test if it doesn't return within
// timeout, so a driver bug in a cancel/cleanup path can't hang the whole
// test run.
func MustWait(t *testing.T, ctx context.Context, drv pipelinedriver.Driver, handle pipelinedriver.Handle, timeout time.Duration) (pipelinedriver.Exit, error) {
	t.Helper()

	type result struct {
		exit pipelinedriver.Exit
		err  error
	}
	done := make(chan result, 1)
	go func() {
		exit, err := drv.Wait(ctx, handle)
		done <- result{exit: exit, err: err}
	}()

	select {
	case r := <-done:
		return r.exit, r.err
	case <-time.After(timeout):
		t.Fatalf("Wait did not return within %s", timeout)
		return pipelinedriver.Exit{}, nil
	}
}
