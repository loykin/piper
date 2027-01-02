package hostserver_test

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
)

// load starts a server that never listens, as one that loads a model.
func (f *fixture) load(name string, port int) (hostserver.Server, error) {
	return f.Start(hostserver.Server{ProjectID: "proj", Name: name, Port: port, ReadyPath: "/"},
		func(_ context.Context, s hostserver.Server) (hostserver.Launch, error) {
			return hostserver.Launch{Run: func(_ context.Context, onExit func(hostserver.Exit)) error {
				f.engine.Run(s, onExit)
				return nil
			}}, nil
		})
}

func (f *fixture) end(name string) {
	f.t.Helper()
	if err := f.Stop(f.t.Context(), hostserver.Server{ProjectID: "proj", Name: name}, ""); err != nil {
		f.t.Fatal(err)
	}
	f.want(hostserver.StatusStopped)
}

func onePort(port int) string { return fmt.Sprintf("%d-%d", port, port) }

// A port is one server's from its start, before anything listens there, until its end,
// whether it was chosen, written, or found with a server of a former Piper.
func TestPortIsOneServersUntilItsEnd(t *testing.T) {
	port := enginetest.FreePort(t)
	f := newFixtureIn(t, onePort(port))
	refused := func(holder string) {
		t.Helper()
		if _, err := f.load("without", 0); err == nil || !strings.Contains(err.Error(), "no available port") {
			t.Fatalf("a server without a port = %v, want no available port", err)
		}
		_, err := f.load("with", port)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("port %d: %q has it", port, holder)) {
			t.Fatalf("a server with the port = %v, want it refused for %s", err, holder)
		}
	}

	f.engine.Found = []hostserver.Server{{ProjectID: "proj", Name: "former", Port: port, ReadyPath: "/"}}
	if err := f.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	refused("former")
	late := f.engine.OnExit("proj", "former")
	f.end("former")

	// Of two starts at the same time one gets it.
	type start struct {
		hostserver.Server
		err error
	}
	starts := make(chan start, 2)
	for _, name := range []string{"one", "two"} {
		go func() {
			s, err := f.load(name, 0)
			starts <- start{s, err}
		}()
	}
	got, other := <-starts, <-starts
	if got.err != nil {
		got, other = other, got
	}
	if got.err != nil || other.err == nil || got.Port != port {
		t.Fatalf("starts = %+v, %+v; want the port for one of them", got, other)
	}
	f.awaitStarted(2) // with the one found
	if s := f.engine.Started()[1]; s != got.Server {
		t.Fatalf("the engine started %+v, Start returned %+v", s, got.Server)
	}

	// The exit of the one before says nothing about the port.
	late(hostserver.Exit{})
	refused(got.Name)
	f.end(got.Name)

	if _, err := f.load("written", port); err != nil {
		t.Fatalf("the port is not free after its server's end: %v", err)
	}
	refused("written")
	f.end("written")
}

// A port another socket holds through a wildcard address (the server's own
// listener on ":port", or a published container port) is never chosen,
// even though a loopback-only bind would succeed on macOS.
func TestChosenPortIsNotOneHeldByAWildcardListener(t *testing.T) {
	for _, network := range []string{"tcp", "tcp4", "tcp6"} {
		addr := ":0"
		if network == "tcp6" {
			addr = "[::]:0"
		}
		ln, err := net.Listen(network, addr)
		if err != nil {
			if network == "tcp6" {
				continue // no IPv6 on this host
			}
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		f := newFixtureIn(t, onePort(port))
		if s, err := f.load("a", 0); err == nil {
			t.Errorf("%s wildcard listener on %d: chose %d, want no available port", network, port, s.Port)
		}
		_ = ln.Close()
		if s, err := f.load("b", 0); err != nil || s.Port != port {
			t.Errorf("%s: after close chose %d, %v; want %d", network, s.Port, err, port)
		}
	}
}

func TestInvalidPortRange(t *testing.T) {
	for _, portRange := range []string{"", "abc", "100", "200-100"} {
		if _, err := newFixtureIn(t, portRange).load("a", 0); err == nil || !strings.Contains(err.Error(), "invalid port_range") {
			t.Errorf("range %q: %v", portRange, err)
		}
	}
}
