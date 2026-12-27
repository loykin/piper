// Package drivertest provides a reusable contract test suite for servingdriver.Driver
// implementations. Import this package from each driver's _test.go and call the Run
// functions so every backend is verified against the same behavioral contract.
package drivertest

import (
	"context"
	"fmt"
	"testing"

	servingdriver "github.com/loykin/piper/internal/serving/servingdriver"
	"github.com/loykin/piper/internal/workloadlog"
)

// RunContract verifies the core behavioral contract every servingdriver.Driver must satisfy.
// newDriver is called once per sub-test to give each case a clean instance.
func RunContract(t *testing.T, newDriver func() servingdriver.Driver) {
	t.Helper()

	t.Run("Stop/unknown_name_is_not_error", func(t *testing.T) {
		if err := newDriver().Stop(context.Background(), "nonexistent"); err != nil {
			t.Fatalf("Stop on unknown name: %v", err)
		}
	})
	t.Run("Logs/unknown_name_has_no_lines", func(t *testing.T) {
		d := newDriver()
		if err := d.Logs(context.Background(), "nonexistent", "", true, func(l workloadlog.Line) error {
			return fmt.Errorf("line %q", l.Text)
		}); err != nil {
			t.Fatalf("Logs on unknown name: %v", err)
		}
		if err := d.RemoveLog("nonexistent"); err != nil {
			t.Fatalf("RemoveLog on unknown name: %v", err)
		}
	})
}

// RunRecoverableContract verifies the Recoverable contract every recoverable driver must satisfy.
func RunRecoverableContract(t *testing.T, newDriver func() interface {
	servingdriver.Driver
	servingdriver.Recoverable
}) {
	t.Helper()

	t.Run("Recover/empty_state_fires_no_callbacks", func(t *testing.T) {
		err := newDriver().Recover(
			context.Background(),
			func(servingdriver.RecoveredHandle) func(string) {
				t.Fatal("onRecovered called on empty state")
				return nil
			},
			func(servingdriver.RecoveredHandle, string) {
				t.Fatal("onTerminal called on empty state")
			},
		)
		if err != nil {
			t.Fatalf("Recover on empty state: %v", err)
		}
	})
}
