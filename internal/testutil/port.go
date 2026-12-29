package testutil

import (
	"net"
	"sync"
	"testing"
)

var givenPorts sync.Map

// FreePort returns a free port of 127.0.0.1 for a server the test starts. No
// two calls of a test binary get the same one: the port is let go before the
// server takes it, so the OS may offer it again.
func FreePort(t *testing.T) int {
	t.Helper()
	for {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if _, given := givenPorts.LoadOrStore(port, true); !given {
			return port
		}
	}
}
