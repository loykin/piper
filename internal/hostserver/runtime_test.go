package hostserver_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
)

type report struct {
	server         hostserver.Server
	status, reason string
}

type fixture struct {
	*hostserver.Runtime
	t       *testing.T
	engine  *enginetest.Fake
	reports chan report
}

// newFixture is for servers that name their port.
func newFixture(t *testing.T) *fixture { return newFixtureIn(t, "") }

func newFixtureIn(t *testing.T, portRange string) *fixture {
	f := &fixture{t: t, engine: enginetest.NewFake(t), reports: make(chan report, 16)}
	f.Runtime = hostserver.New(f.engine, portRange, func(s hostserver.Server, status, reason string) error {
		f.reports <- report{s, status, reason}
		return nil
	})
	return f
}

func (f *fixture) server(name string) hostserver.Server {
	return hostserver.Server{ProjectID: "proj", Name: name, Port: enginetest.FreePort(f.t), ReadyPath: "/ready"}
}

// start starts s, which answers at once.
func (f *fixture) start(s hostserver.Server) {
	f.t.Helper()
	f.launch(s, func(context.Context) error { return nil }, hostserver.Launch{}, true)
}

func (f *fixture) launch(s hostserver.Server, prepare func(context.Context) error, launch hostserver.Launch, answers bool) {
	f.t.Helper()
	if launch.Run == nil {
		launch.Run = func(_ context.Context, onExit func(hostserver.Exit)) error {
			f.engine.Run(s, onExit)
			if answers {
				f.engine.Answer(s)
			}
			return nil
		}
	}
	if _, err := f.Start(s, func(ctx context.Context, _ hostserver.Server) (hostserver.Launch, error) { return launch, prepare(ctx) }); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) want(status string) report {
	f.t.Helper()
	select {
	case r := <-f.reports:
		if r.status != status {
			f.t.Fatalf("report = %+v, want %s", r, status)
		}
		return r
	case <-time.After(10 * time.Second):
		f.t.Fatalf("no report, want %s", status)
		return report{}
	}
}

func (f *fixture) quiet(within time.Duration) {
	f.t.Helper()
	select {
	case r := <-f.reports:
		f.t.Fatalf("unexpected report: %+v", r)
	case <-time.After(within):
	}
}

// awaitStarted waits for the start to have reached the engine.
func (f *fixture) awaitStarted(n int) {
	f.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); len(f.engine.Started()) < n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("%d servers started, want %d", len(f.engine.Started()), n)
		}
	}
}

func ready(context.Context) error { return nil }

func TestStartReturnsAtOnceAndReportsRunning(t *testing.T) {
	f := newFixture(t)
	s, prepared := f.server("a"), make(chan struct{})
	f.launch(s, func(context.Context) error { <-prepared; return nil }, hostserver.Launch{}, true)
	if got := f.Active(); !slices.Equal(got, []hostserver.Server{s}) {
		t.Fatalf("active while it starts = %+v", got)
	}
	f.quiet(50 * time.Millisecond)
	close(prepared)
	if r := f.want(hostserver.StatusRunning); r.server != s || r.reason != "" {
		t.Fatalf("report = %+v", r)
	}
}

func TestStartRefusesAnActiveName(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	f.start(s)
	if _, err := f.Start(s, nil); err == nil || !strings.Contains(err.Error(), "already active") {
		t.Fatalf("second start = %v", err)
	}
	f.want(hostserver.StatusRunning)
	other := s
	other.ProjectID, other.Port = "proj2", enginetest.FreePort(t)
	f.start(other)
	f.want(hostserver.StatusRunning)
}

// A start that fails is reported, before the engine and in it, and the name is free.
func TestStartFailureIsReported(t *testing.T) {
	broken := errors.New("no such image")
	f := newFixture(t)
	s := f.server("a")
	f.launch(s, func(context.Context) error { return broken }, hostserver.Launch{}, true)
	if r := f.want(hostserver.StatusFailed); r.reason != broken.Error() {
		t.Fatalf("reason = %q", r.reason)
	}
	f.launch(s, ready, hostserver.Launch{Run: func(context.Context, func(hostserver.Exit)) error { return broken }}, true)
	if r := f.want(hostserver.StatusFailed); r.reason != broken.Error() {
		t.Fatalf("reason = %q", r.reason)
	}
	if got := f.Active(); len(got) != 0 {
		t.Fatalf("active = %+v", got)
	}
}

// The states of docs/architecture/execution-model.md, "State ownership": in
// each of them a stop leaves nothing running and is the last thing reported, as
// stopped even when the kill makes the server exit with an error.
func TestStopEndsTheServerInEveryState(t *testing.T) {
	pulling := make(chan struct{})
	pull := func(ctx context.Context) error { pulling <- struct{}{}; <-ctx.Done(); return ctx.Err() }
	for _, tc := range []struct {
		name  string
		start func(*fixture, hostserver.Server)
	}{
		{"never started", func(*fixture, hostserver.Server) {}},
		{"being prepared", func(f *fixture, s hostserver.Server) {
			f.launch(s, pull, hostserver.Launch{}, true)
			<-pulling
		}},
		{"being started", func(f *fixture, s hostserver.Server) {
			f.launch(s, ready, hostserver.Launch{Run: func(ctx context.Context, _ func(hostserver.Exit)) error { return pull(ctx) }}, true)
			<-pulling
		}},
		{"being started, started all the same", func(f *fixture, s hostserver.Server) {
			f.launch(s, ready, hostserver.Launch{Run: func(ctx context.Context, onExit func(hostserver.Exit)) error {
				_ = pull(ctx)
				f.engine.Run(s, onExit)
				return nil
			}}, true)
			<-pulling
		}},
		{"not answering yet", func(f *fixture, s hostserver.Server) {
			f.launch(s, ready, hostserver.Launch{}, false)
			f.awaitStarted(1)
		}},
		{"running", func(f *fixture, s hostserver.Server) {
			f.start(s)
			f.want(hostserver.StatusRunning)
		}},
		{"over", func(f *fixture, s hostserver.Server) {
			f.start(s)
			f.want(hostserver.StatusRunning)
			f.engine.Exit(s.ProjectID, s.Name, hostserver.Exit{Failed: true})
			f.want(hostserver.StatusFailed)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			s, startedAtStop := f.server("a"), 0
			tc.start(f, s)
			f.engine.OnStop = func(hostserver.Server) { startedAtStop = len(f.engine.Started()) }
			if len(f.Active()) == 0 {
				// By the time it acts, the name can be the next server's.
				startedAtStop = len(f.engine.Started())
				f.engine.OnStop = func(hostserver.Server) { t.Error("the engine was asked to stop one that does not run") }
			}
			if err := f.Stop(t.Context(), s, ""); err != nil {
				t.Fatal(err)
			}
			if len(f.reports) == 0 {
				t.Fatal("Stop returned without a report")
			}
			for len(f.reports) > 0 {
				if r := f.want(hostserver.StatusStopped); r.reason != "" {
					t.Fatalf("report = %+v", r)
				}
			}
			f.quiet(50 * time.Millisecond)
			if n := len(f.engine.Started()); n != startedAtStop {
				t.Fatalf("%d started, the engine was stopped after %d", n, startedAtStop)
			}
			if got := f.Active(); len(got) != 0 {
				t.Fatalf("active = %+v", got)
			}
		})
	}
}

// Stop releases the name even when the engine says late that the server exited; that
// says nothing about the next one.
func TestLateExitIsNotTheNextServers(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	f.start(s)
	f.want(hostserver.StatusRunning)
	late := f.engine.OnExit(s.ProjectID, s.Name)
	if err := f.Stop(t.Context(), s, ""); err != nil {
		t.Fatal(err)
	}
	for len(f.reports) > 0 {
		f.want(hostserver.StatusStopped)
	}
	f.start(s)
	f.want(hostserver.StatusRunning)
	late(hostserver.Exit{})
	f.quiet(100 * time.Millisecond)
	if got := f.Active(); !slices.Equal(got, []hostserver.Server{s}) {
		t.Fatalf("active = %+v", got)
	}
}

// The engine stops by name, so nobody gets the name while a stop is under way, also
// when the server is seen to exit before the stop returns.
func TestNameIsTakenUntilTheStopIsOver(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	f.start(s)
	f.want(hostserver.StatusRunning)
	stopping, release := make(chan struct{}), make(chan struct{})
	f.engine.OnStop = func(hostserver.Server) { stopping <- struct{}{}; <-release }
	stopped := make(chan error, 2)
	stop := func() { stopped <- f.Stop(t.Context(), s, "") }
	go stop()
	<-stopping
	go stop() // a second one, which must not reach the next server
	f.engine.Exit(s.ProjectID, s.Name, hostserver.Exit{Failed: true})
	f.quiet(50 * time.Millisecond)
	if _, err := f.Start(s, nil); err == nil {
		t.Fatal("started while the former one is being stopped")
	}
	close(release)
	for range 2 {
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		f.want(hostserver.StatusStopped)
	}
	if n := len(stopping); n != 0 {
		t.Fatalf("%d more stops reached the engine", n)
	}
	f.start(s)
	f.want(hostserver.StatusRunning)
	f.quiet(50 * time.Millisecond)
	if got := f.Active(); !slices.Equal(got, []hostserver.Server{s}) {
		t.Fatalf("active = %+v", got)
	}
}

func TestFailedStopKeepsTheServerActive(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	f.start(s)
	f.want(hostserver.StatusRunning)
	broken := errors.New("stop failed")
	f.engine.FailStops(broken)
	if err := f.Stop(t.Context(), s, ""); !errors.Is(err, broken) {
		t.Fatalf("Stop = %v", err)
	}
	f.quiet(50 * time.Millisecond)
	if _, err := f.Start(s, nil); err == nil {
		t.Fatal("started a second server")
	}
	// It was asked to end, so that is what its exit is.
	f.engine.Exit(s.ProjectID, s.Name, hostserver.Exit{Failed: true})
	f.want(hostserver.StatusStopped)
}

// A stop that fails ends nothing: the server is watched on, whether it answers later
// or not in time.
func TestFailedStopOfAStartingServer(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		answers      bool
	}{{"answers later", hostserver.StatusRunning, true}, {"does not answer in time", hostserver.StatusStopped, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			s := f.server("a")
			f.launch(s, ready, hostserver.Launch{ReadyTimeout: 2 * time.Second}, false)
			f.awaitStarted(1)
			broken := errors.New("daemon unavailable")
			f.engine.FailStops(broken)
			if err := f.Stop(t.Context(), s, ""); !errors.Is(err, broken) {
				t.Fatalf("Stop = %v", err)
			}
			f.engine.FailStops(nil)
			if tc.answers {
				f.engine.Answer(s)
			}
			f.want(tc.status)
			if active := len(f.Active()) == 1; active != tc.answers {
				t.Fatalf("active = %v", active)
			}
		})
	}
}

// The reason of a failure has the last line of the log without the secrets.
func TestExitIsReported(t *testing.T) {
	for _, tc := range []struct {
		name, status, reason string
		exit                 hostserver.Exit
	}{
		{"with an error", hostserver.StatusFailed, "exited; last output: no jupyterlab for [REDACTED]", hostserver.Exit{Failed: true, LastLine: "no jupyterlab for tok-1234"}},
		{"without output", hostserver.StatusFailed, "exited without output", hostserver.Exit{Failed: true}},
		{"without an error", hostserver.StatusStopped, "", hostserver.Exit{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			s := f.server("a")
			f.launch(s, ready, hostserver.Launch{Secrets: []string{"tok-1234"}}, false)
			f.awaitStarted(1)
			f.engine.Exit(s.ProjectID, s.Name, tc.exit)
			if r := f.want(tc.status); r.reason != tc.reason {
				t.Fatalf("reason = %q, want %q", r.reason, tc.reason)
			}
			f.quiet(50 * time.Millisecond)
			if got := f.Active(); len(got) != 0 {
				t.Fatalf("active = %+v", got)
			}
		})
	}
}

// A server that does not answer in time is stopped and reported failed, once, with
// the last line of its log. One that cannot be stopped stays active.
func TestNotReadyInTime(t *testing.T) {
	for name, stopErr := range map[string]error{"stopped": nil, "cannot be stopped": errors.New("stop failed")} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.engine.Printed = []string{"starting", "cannot log in with hunter2-secret", " "}
			f.engine.FailStops(stopErr)
			stops := make(chan hostserver.Server, 4)
			f.engine.OnStop = func(s hostserver.Server) { stops <- s }
			s := f.server("a")
			f.launch(s, ready, hostserver.Launch{Secrets: []string{"hunter2-secret"}, ReadyTimeout: 50 * time.Millisecond}, false)
			want := "health check /ready did not succeed within 50ms; last output: cannot log in with [REDACTED]"
			if r := f.want(hostserver.StatusFailed); r.reason != want {
				t.Fatalf("reason = %q, want %q", r.reason, want)
			}
			if got := <-stops; got != s {
				t.Fatalf("stopped %+v", got)
			}
			f.quiet(50 * time.Millisecond)
			if active := len(f.Active()) == 1; active != (stopErr != nil) {
				t.Fatalf("active = %v", active)
			}
		})
	}
}

// A server that a former Piper started may still install or load: it is running when
// it answers, and not before.
func TestRecoveredServerRunsWhenItAnswers(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	f.engine.Found = []hostserver.Server{s}
	if err := f.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.Active(); !slices.Equal(got, []hostserver.Server{s}) {
		t.Fatalf("active = %+v", got)
	}
	f.quiet(700 * time.Millisecond)
	f.engine.Answer(s)
	if r := f.want(hostserver.StatusRunning); r.server != s {
		t.Fatalf("report = %+v", r)
	}
	if err := f.Stop(t.Context(), s, ""); err != nil {
		t.Fatal(err)
	}
	f.want(hostserver.StatusStopped)
}

// Nobody stopped one that was gone when Piper started, and nothing says it failed.
func TestLostServersSaySo(t *testing.T) {
	f := newFixture(t)
	f.engine.Ended = map[string]hostserver.Exit{"gone": {Lost: true}}
	if err := f.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r := f.want(hostserver.StatusStopped); r.server.Name != "gone" || r.reason != history.ReasonLost {
		t.Fatalf("report = %+v", r)
	}
}

// What to mask in the output of a recovered server is not known.
func TestRecoveredEndsHaveNoOutput(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	exit := hostserver.Exit{Failed: true, LastLine: "logging in with hunter2-secret"}
	f.engine.Found = []hostserver.Server{s}
	f.engine.Ended = map[string]hostserver.Exit{"dead": exit}
	if err := f.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.engine.Exit(s.ProjectID, s.Name, exit)
	for _, name := range []string{"dead", "a"} {
		if r := f.want(hostserver.StatusFailed); r.server.Name != name || r.reason != "exited with an error; see its log" {
			t.Fatalf("report = %+v, want %s", r, name)
		}
	}
	if got := f.Active(); len(got) != 0 {
		t.Fatalf("active = %+v", got)
	}
}

// A stop is of one deployment: a later one of the same name runs on.
func TestStopOfAnEarlierDeployment(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	s.Deployment = "second"
	f.engine.Found = []hostserver.Server{s}
	if err := f.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := s
	first.Deployment = "first"
	if err := f.Stop(t.Context(), first, "replaced"); err != nil {
		t.Fatal(err)
	}
	if r := f.want(hostserver.StatusStopped); r.server.Deployment != "first" || r.reason != "replaced" {
		t.Fatalf("report = %+v", r)
	}
	if got := f.Active(); !slices.Equal(got, []hostserver.Server{s}) {
		t.Fatalf("active = %+v", got)
	}
}

// Piper ends a server that is late while somebody stops it: it failed, and that is
// not the last report, or nobody would know that it is over.
func TestStopOfAServerThatIsEndedForBeingLate(t *testing.T) {
	f := newFixture(t)
	s := f.server("a")
	stopping, release := make(chan struct{}), make(chan struct{})
	f.engine.OnStop = func(hostserver.Server) { close(stopping); <-release }
	f.launch(s, ready, hostserver.Launch{ReadyTimeout: 50 * time.Millisecond}, false)
	<-stopping
	stopped := make(chan error, 1)
	go func() { stopped <- f.Stop(t.Context(), s, "replaced") }()
	time.Sleep(50 * time.Millisecond) // it waits for the name by now
	close(release)
	f.want(hostserver.StatusFailed)
	if r := f.want(hostserver.StatusStopped); r.reason != "replaced" {
		t.Fatalf("report = %+v", r)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}
