//go:build !windows

package execplane

import (
	"os"
	"syscall"
)

// signalOthers sends s to every other process of this container.
func signalOthers(s os.Signal) {
	if s, ok := s.(syscall.Signal); ok {
		_ = syscall.Kill(-1, s)
	}
}
