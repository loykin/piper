// Package hostserver runs the long-running servers of this host: notebooks and
// services on docker and baremetal. Runtime is the only place that judges their
// state; an Engine is how the host runs them. Neither knows what it runs.
package hostserver

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/workloadlog"
)

// What a Runtime reports of a server. That one is starting is not reported:
// whoever asked for the start knows.
const (
	StatusRunning = "running"
	StatusStopped = "stopped"
	StatusFailed  = "failed"
)

// Server is one long-running server on this host. The engine keeps all of it with
// the workload, so a restart of Piper finds everything it needs there.
type Server struct {
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	// Deployment tells this server from an earlier one of its name; empty where
	// nobody asks.
	Deployment string `json:"deployment,omitempty"`
	Port       int    `json:"port"`       // on 127.0.0.1; zero: Start chooses
	ReadyPath  string `json:"ready_path"` // answers once the server is up
}

// ID names a server on the host: its container, its files.
func ID(projectID, name string) string { return projectID + "__" + name }

func (s Server) ID() string       { return ID(s.ProjectID, s.Name) }
func (s Server) Endpoint() string { return fmt.Sprintf("http://127.0.0.1:%d", s.Port) }

// Exit is how a server ended.
type Exit struct {
	Failed   bool
	Lost     bool   // it was gone when Piper started, and nothing tells how it ended
	LastLine string // of its log, when it failed; not masked
}

// Launch is one start of a server.
type Launch struct {
	// Run starts the server. ctx ends when the start is stopped. After an error
	// nothing of it runs.
	Run          func(ctx context.Context, onExit func(Exit)) error
	Secrets      []string      // masked in a reported reason
	ReadyTimeout time.Duration // from the end of Run on; zero: no limit
}

// Engine is what a host runtime does to a server. Starting one is not in it: what
// it needs for that differs, so each engine has its own Run for Launch.Run.
type Engine interface {
	// Stop returns when nothing of the server is left but its log. A server that
	// is gone already is a success.
	Stop(ctx context.Context, projectID, name string) error
	// Recover finds the servers a former Piper started. It calls found for one
	// that lives, and the returned function when that one exits; ended for one
	// that is over.
	Recover(ctx context.Context, found func(Server) (onExit func(Exit)), ended func(Server, Exit)) error
	// Logs reads the server's log as workloadlog.Read does, unmasked.
	Logs(ctx context.Context, projectID, name, cursor string, follow bool, emit func(workloadlog.Line) error) error
	// RemoveLog deletes what is kept of the log of a stopped server.
	RemoveLog(projectID, name string) error
}

// Runtime has the life of every server of one kind (docs/architecture/execution-model.md,
// "State ownership").
type Runtime struct {
	engine    Engine
	portRange string // "START-END", for a server without a port
	report    func(s Server, status, reason string) error

	mu      sync.Mutex
	servers map[string]*active // by Server.ID
}

type active struct {
	Server
	ctx       context.Context // ends with the server
	over      context.CancelFunc
	starting  context.Context // of prepare and Run; ends with a stop too
	interrupt context.CancelFunc
	started   chan struct{} // closed when Run has returned
	ending    sync.Mutex    // held while it is stopped and to end it: until a stop is over, no other server gets the name
	end       *outcome      // set when Piper ends the server, however it exits then
}

type outcome struct{ status, reason string }

// New returns a Runtime on engine. A server that names no port gets one of
// portRange, "START-END". report gets every state it judges.
func New(engine Engine, portRange string, report func(s Server, status, reason string) error) *Runtime {
	return &Runtime{engine: engine, portRange: portRange, report: report, servers: map[string]*active{}}
}

// Start registers the server and returns it with its port. It refuses a name or a
// port that an active server has. The rest of the start, prepare first, runs in the
// background and is reported.
func (r *Runtime) Start(s Server, prepare func(context.Context, Server) (Launch, error)) (Server, error) {
	a, err := r.claim(s)
	if err != nil {
		return Server{}, err
	}
	go func() {
		launch, err := prepare(a.starting, a.Server)
		if err == nil {
			err = launch.Run(a.starting, func(e Exit) {
				e.LastLine = redact.Values(e.LastLine, launch.Secrets)
				go r.exited(a, exitOutcome(e, "exited without output"))
			})
		}
		close(a.started)
		if err != nil {
			r.exited(a, outcome{StatusFailed, err.Error()})
			return
		}
		r.awaitReady(a, launch)
	}()
	return a.Server, nil
}

// Stop ends the server s and reports it stopped, with reason. It ends a start that is under way
// first, so that nothing can come up after it. When the engine fails, the server is
// still there and its state is reported on. One that is not active does not run, so
// the engine, which would stop whatever has the name by then, is not asked.
func (r *Runtime) Stop(ctx context.Context, s Server, reason string) error {
	r.mu.Lock()
	a := r.servers[s.ID()]
	if a == nil || a.Deployment != s.Deployment {
		defer r.mu.Unlock()
		return r.report(s, StatusStopped, reason)
	}
	if a.end == nil {
		a.end = &outcome{StatusStopped, reason}
	}
	a.interrupt()
	r.mu.Unlock()
	select {
	case <-a.started:
	case <-ctx.Done():
		return ctx.Err()
	}
	a.ending.Lock()
	defer a.ending.Unlock()
	if r.has(a) {
		if err := r.engine.Stop(ctx, s.ProjectID, s.Name); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch now := r.servers[s.ID()]; {
	case now == a:
		a.over()
		delete(r.servers, a.ID())
	case now != nil && now.Deployment == s.Deployment:
		return nil // it ended meanwhile, and the name was started again
	}
	return r.report(s, StatusStopped, reason)
}

// Recover takes over the servers a former Piper started. Call it once, at startup.
// What to mask in their output is not known, so a reason does not have any.
func (r *Runtime) Recover(ctx context.Context) error {
	const noOutput = "exited with an error; see its log"
	return r.engine.Recover(ctx, func(s Server) func(Exit) {
		r.mu.Lock()
		a := r.register(s)
		r.mu.Unlock()
		close(a.started)
		go r.awaitReady(a, Launch{})
		return func(e Exit) { go r.exited(a, exitOutcome(Exit{Failed: e.Failed}, noOutput)) }
	}, func(s Server, e Exit) {
		r.tell(s, exitOutcome(Exit{Failed: e.Failed, Lost: e.Lost}, noOutput))
	})
}

// Active returns the servers that are starting or running.
func (r *Runtime) Active() []Server {
	r.mu.Lock()
	defer r.mu.Unlock()
	servers := make([]Server, 0, len(r.servers))
	for _, a := range r.servers {
		servers = append(servers, a.Server)
	}
	return servers
}

// Logs reads the server's log as workloadlog.Read does, unmasked.
func (r *Runtime) Logs(ctx context.Context, projectID, name, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	return r.engine.Logs(ctx, projectID, name, cursor, follow, emit)
}

// RemoveLog deletes what is kept of the log of a stopped server.
func (r *Runtime) RemoveLog(projectID, name string) error {
	return r.engine.RemoveLog(projectID, name)
}

// claim registers s with its port, or refuses it.
func (r *Runtime) claim(s Server) (*active, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.servers[s.ID()] != nil {
		return nil, fmt.Errorf("%q is already active", s.Name)
	}
	port, err := r.port(s)
	if err != nil {
		return nil, err
	}
	s.Port = port
	return r.register(s), nil
}

// register is called with r.mu held.
func (r *Runtime) register(s Server) *active {
	a := &active{Server: s, started: make(chan struct{})}
	a.ctx, a.over = context.WithCancel(context.Background())
	a.starting, a.interrupt = context.WithCancel(a.ctx)
	r.servers[s.ID()] = a
	return a
}

// awaitReady reports the server running once it answers, and ends one that does
// not in time.
func (r *Runtime) awaitReady(a *active, launch Launch) {
	ctx := a.ctx
	if launch.ReadyTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, launch.ReadyTimeout)
		defer cancel()
	}
	if process.WaitReady(ctx, a.Endpoint()+a.ReadyPath) == nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.servers[a.ID()] == a {
			r.tell(a.Server, outcome{status: StatusRunning})
		}
		return
	}
	if a.ctx.Err() != nil {
		return // it is over: reported there
	}

	late := outcome{StatusFailed, fmt.Sprintf("health check %s did not succeed within %s", a.ReadyPath, launch.ReadyTimeout)}
	last := workloadlog.Last(func(emit func(workloadlog.Line) error) error {
		return r.engine.Logs(a.ctx, a.ProjectID, a.Name, "", false, emit)
	})
	if last != "" {
		late.reason += "; last output: " + redact.Values(last, launch.Secrets)
	}
	a.ending.Lock()
	defer a.ending.Unlock()
	r.mu.Lock()
	over := r.servers[a.ID()] != a
	if a.end == nil {
		a.end = &late
	}
	r.mu.Unlock()
	if over {
		return
	}
	if err := r.engine.Stop(context.Background(), a.ProjectID, a.Name); err != nil {
		slog.Warn("host server: cannot stop one that did not become ready", "project_id", a.ProjectID, "name", a.Name, "err", err)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.tell(a.Server, late) // it stays active: it still runs
		return
	}
	r.ended(a, late)
}

func (r *Runtime) has(a *active) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.servers[a.ID()] == a
}

// exited is told that the server is gone. An exit during a stop belongs to the stop,
// which it waits for; an engine can tell of it before the stop returns.
func (r *Runtime) exited(a *active, o outcome) {
	a.ending.Lock()
	defer a.ending.Unlock()
	r.ended(a, o)
}

// ended reports the end of the server, unless it was reported, and gives its name
// free. It is called with a.ending held.
func (r *Runtime) ended(a *active, o outcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.servers[a.ID()] != a {
		return
	}
	if a.end != nil {
		o = *a.end
	}
	a.over()
	delete(r.servers, a.ID())
	r.tell(a.Server, o)
}

func (r *Runtime) tell(s Server, o outcome) {
	if o.status == StatusFailed {
		slog.Warn("host server failed", "project_id", s.ProjectID, "name", s.Name, "reason", o.reason)
	}
	if err := r.report(s, o.status, o.reason); err != nil {
		slog.Warn("host server: report failed", "project_id", s.ProjectID, "name", s.Name, "status", o.status, "err", err)
	}
}

// exitOutcome judges a server that exited on its own.
func exitOutcome(e Exit, noOutput string) outcome {
	switch {
	case e.Lost:
		return outcome{StatusStopped, history.ReasonLost}
	case !e.Failed:
		return outcome{status: StatusStopped}
	case e.LastLine == "":
		return outcome{StatusFailed, noOutput}
	default:
		return outcome{StatusFailed, "exited; last output: " + e.LastLine}
	}
}
