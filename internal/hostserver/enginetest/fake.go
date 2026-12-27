// Package enginetest has the contract test of the hostserver engines, and an engine
// without a host for the tests above them.
package enginetest

import (
	"context"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/workloadlog"
)

// Fake is an engine whose servers are listeners of the test. Set its fields before
// a runtime uses it.
type Fake struct {
	t *testing.T

	Printed []string                   // the log of every server
	OnStop  func(hostserver.Server)    // gets the server that runs, or one with its names only
	Found   []hostserver.Server        // living ones that Recover finds
	Ended   map[string]hostserver.Exit // by name: the ones of project "proj" it finds over

	mu      sync.Mutex
	stopErr error
	started []hostserver.Server
	running map[string]*fakeServer // by hostserver.ID
}

type fakeServer struct {
	hostserver.Server
	onExit func(hostserver.Exit)
	http   *http.Server
}

var _ hostserver.Engine = (*Fake)(nil)

func NewFake(t *testing.T) *Fake {
	f := &Fake{t: t, running: map[string]*fakeServer{}}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, s := range f.running {
			if s.http != nil {
				_ = s.http.Close()
			}
		}
	})
	return f
}

// Run starts a server that does not answer yet.
func (f *Fake) Run(s hostserver.Server, onExit func(hostserver.Exit)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, s)
	f.running[s.ID()] = &fakeServer{Server: s, onExit: onExit}
}

// Answer lets the running server answer on its port, at its ReadyPath only.
func (f *Fake) Answer(s hostserver.Server) {
	f.t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port)))
	if err != nil {
		f.t.Error(err)
		return
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != s.ReadyPath {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})}
	f.mu.Lock()
	f.running[s.ID()].http = srv
	f.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
}

// Started returns the servers Run got.
func (f *Fake) Started() []hostserver.Server {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.started)
}

// Exit ends the running server as if on its own.
func (f *Fake) Exit(projectID, name string, e hostserver.Exit) {
	if s := f.take(projectID, name); s != nil {
		s.onExit(e)
	}
}

// OnExit returns the function that reports the running server's exit, for one that
// comes late.
func (f *Fake) OnExit(projectID, name string) func(hostserver.Exit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[hostserver.ID(projectID, name)].onExit
}

func (f *Fake) take(projectID, name string) *fakeServer {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := hostserver.ID(projectID, name)
	s := f.running[id]
	delete(f.running, id)
	if s != nil && s.http != nil {
		_ = s.http.Close()
	}
	return s
}

// FailStops makes Stop fail with err, after which the server runs on; nil ends that.
func (f *Fake) FailStops(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopErr = err
}

// Stop kills the server, which then exits with an error.
func (f *Fake) Stop(_ context.Context, projectID, name string) error {
	if f.OnStop != nil {
		s := hostserver.Server{ProjectID: projectID, Name: name}
		f.mu.Lock()
		if r := f.running[s.ID()]; r != nil {
			s = r.Server
		}
		f.mu.Unlock()
		f.OnStop(s)
	}
	f.mu.Lock()
	err := f.stopErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	f.Exit(projectID, name, hostserver.Exit{Failed: true, LastLine: "killed"})
	return nil
}

func (f *Fake) Recover(_ context.Context, found func(hostserver.Server) func(hostserver.Exit), ended func(hostserver.Server, hostserver.Exit)) error {
	for _, s := range f.Found {
		f.Run(s, found(s))
	}
	for name, e := range f.Ended {
		ended(hostserver.Server{ProjectID: "proj", Name: name}, e)
	}
	return nil
}

func (f *Fake) Logs(_ context.Context, _, _, _ string, _ bool, emit func(workloadlog.Line) error) error {
	for _, text := range f.Printed {
		if err := emit(workloadlog.Line{Text: text}); err != nil {
			return err
		}
	}
	return nil
}

func (f *Fake) RemoveLog(string, string) error { return nil }

// FreePort returns a port of the loopback interface that nothing listens on.
func FreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}
