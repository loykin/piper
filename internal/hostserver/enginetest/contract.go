package enginetest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/workloadlog"
)

// Opened is an engine as one Piper has it. Run starts a server that runs the shell
// script, which finds the address to listen on in $LISTEN_HOST.
type Opened struct {
	hostserver.Engine
	Run func(ctx context.Context, s hostserver.Server, script string, onExit func(hostserver.Exit)) error
}

// httpServer answers on a port until it is stopped, and exits with an error when
// it is asked for /crash. perl is on macOS and in every Debian image.
func httpServer(port int) string {
	return fmt.Sprintf(`echo serving; exec perl -MIO::Socket::INET -e '
$l = IO::Socket::INET->new(LocalAddr => $ENV{LISTEN_HOST}, LocalPort => %d, Listen => 9, ReuseAddr => 1) or die "cannot listen: $!";
while ($c = $l->accept) {
	$first = <$c>;
	while (<$c>) { last if /^\r?\n/ }
	print $c "HTTP/1.0 200 OK\r\nContent-Length: 0\r\n\r\n";
	close $c;
	if ($first =~ /crash/) { print STDERR "crashed\n"; exit 3 }
}'`, port)
}

type host struct {
	t *testing.T
	Opened
}

// RunContract verifies what every engine must do. open opens the servers of the kind
// on the host of the test t, again and again, as a Piper does at each start.
func RunContract(t *testing.T, open func(t *testing.T, kind string) Opened) {
	server := func(t *testing.T, name string) hostserver.Server {
		return hostserver.Server{ProjectID: "contract", Name: name, Deployment: "of-" + name, Port: FreePort(t), ReadyPath: "/ready"}
	}
	first := func(t *testing.T) host { return host{t, open(t, "contract")} }

	t.Run("a name it does not know", func(t *testing.T) {
		h := first(t)
		if err := h.Stop(t.Context(), "contract", "nobody"); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if lines := h.logged("nobody", true); len(lines) != 0 {
			t.Fatalf("log = %q", lines)
		}
		if err := h.RemoveLog("contract", "nobody"); err != nil {
			t.Fatalf("RemoveLog: %v", err)
		}
		if err := h.Recover(t.Context(), func(s hostserver.Server) func(hostserver.Exit) {
			t.Fatalf("found %+v", s)
			return nil
		}, func(s hostserver.Server, _ hostserver.Exit) { t.Fatalf("found %+v over", s) }); err != nil {
			t.Fatalf("Recover: %v", err)
		}
	})
	t.Run("stopped and started again", func(t *testing.T) {
		h, s := first(t), server(t, "again")
		for range 3 {
			h.run(s, httpServer(s.Port))
			h.ready(s)
			if lines := h.logged(s.Name, false); !slices.Equal(lines, []string{"serving"}) {
				t.Fatalf("log = %q", lines)
			}
			h.stop(s)
			if answers(s, "/ready") {
				t.Fatal("it answers after its stop")
			}
		}
		h.stop(s) // what is gone is stopped
	})
	t.Run("stopped before it answers", func(t *testing.T) {
		h, s := first(t), server(t, "silent")
		h.run(s, "exec sleep 600")
		h.stop(s)
		h.run(s, httpServer(s.Port))
		h.ready(s)
	})
	t.Run("exits", func(t *testing.T) {
		h, s := first(t), server(t, "exits")
		// On one stream: Docker does not keep the order between the two.
		if got, want := WaitExit(t, h.run(s, "exec >&2; echo one; echo no such module; exit 3")), (hostserver.Exit{Failed: true, LastLine: "no such module"}); got != want {
			t.Fatalf("exit = %+v, want %+v", got, want)
		}
		h.stop(s)
		if got := WaitExit(t, h.run(s, "echo bye")); got != (hostserver.Exit{}) {
			t.Fatalf("exit = %+v", got)
		}
		exited := h.run(s, httpServer(s.Port))
		h.ready(s)
		answers(s, "/crash")
		if got, want := WaitExit(t, exited), (hostserver.Exit{Failed: true, LastLine: "crashed"}); got != want {
			t.Fatalf("exit = %+v, want %+v", got, want)
		}
	})
	t.Run("names that begin alike", func(t *testing.T) {
		// A project id is a UUID or a name, with up to 63 characters.
		h, long := first(t), strings.Repeat("house-price-", 5)
		a, b := server(t, long+"v1"), server(t, long+"v2")
		h.run(a, httpServer(a.Port))
		h.run(b, httpServer(b.Port))
		h.ready(a)
		h.ready(b)
		h.stop(a)
		if !answers(b, "/ready") {
			t.Fatal("the other one was stopped too")
		}
	})
	t.Run("one name in two kinds", func(t *testing.T) {
		h, other := first(t), host{t, open(t, "another-kind")}
		a, b := server(t, "same"), server(t, "same")
		h.run(a, httpServer(a.Port))
		other.run(b, httpServer(b.Port))
		h.ready(a)
		other.ready(b)
		for _, piper := range []struct {
			host
			own hostserver.Server
		}{{first(t), a}, {host{t, open(t, "another-kind")}, b}} {
			if found, _ := piper.recover(); !slices.Equal(found, []hostserver.Server{piper.own}) {
				t.Fatalf("found %+v, want %+v", found, piper.own)
			}
		}
		h.stop(a)
		if err := h.RemoveLog("contract", a.Name); err != nil {
			t.Fatalf("RemoveLog: %v", err)
		}
		if !answers(b, "/ready") || len(other.logged(b.Name, false)) == 0 {
			t.Fatal("the other kind lost its server or its log")
		}
	})
	t.Run("found by the next Piper", func(t *testing.T) {
		h, stopped, crashed := first(t), server(t, "stopped"), server(t, "crashed")
		for _, s := range []hostserver.Server{stopped, crashed} {
			h.run(s, httpServer(s.Port))
			h.ready(s)
		}
		other := host{t, open(t, "another-kind")}
		if found, _ := other.recover(); len(found) != 0 {
			t.Fatalf("another kind of server found %+v", found)
		}
		next := first(t)
		found, exits := next.recover()
		slices.SortFunc(found, func(a, b hostserver.Server) int { return strings.Compare(a.Name, b.Name) })
		if want := []hostserver.Server{crashed, stopped}; !slices.Equal(found, want) {
			t.Fatalf("found %+v, want %+v", found, want)
		}
		if lines := next.logged(stopped.Name, false); !slices.Equal(lines, []string{"serving"}) {
			t.Fatalf("log = %q", lines)
		}
		answers(crashed, "/crash")
		WaitExit(t, exits[crashed.Name])
		next.stop(stopped)
		WaitExit(t, exits[stopped.Name])
		if answers(stopped, "/ready") {
			t.Fatal("it answers after its stop")
		}
		if found, _ := first(t).recover(); len(found) != 0 {
			t.Fatalf("after all are gone, found %+v", found)
		}
	})
}

func (h host) run(s hostserver.Server, script string) <-chan hostserver.Exit {
	h.t.Helper()
	exited := make(chan hostserver.Exit, 1)
	if err := h.Run(h.t.Context(), s, script, func(e hostserver.Exit) { exited <- e }); err != nil {
		h.t.Fatalf("Run: %v", err)
	}
	h.t.Cleanup(func() { _ = h.Stop(context.Background(), s.ProjectID, s.Name) })
	return exited
}

func (h host) stop(s hostserver.Server) {
	h.t.Helper()
	if err := h.Stop(h.t.Context(), s.ProjectID, s.Name); err != nil {
		h.t.Fatalf("Stop: %v", err)
	}
}

func (h host) logged(name string, follow bool) (lines []string) {
	h.t.Helper()
	if err := h.Logs(h.t.Context(), "contract", name, "", follow, func(l workloadlog.Line) error {
		lines = append(lines, l.Text)
		return nil
	}); err != nil {
		h.t.Fatalf("Logs: %v", err)
	}
	return lines
}

func (h host) recover() (found []hostserver.Server, exits map[string]chan hostserver.Exit) {
	h.t.Helper()
	return Recover(h.t, h.Engine)
}

// Recover returns the servers e finds, all of which must live, and their exits by
// name.
func Recover(t *testing.T, e hostserver.Engine) (found []hostserver.Server, exits map[string]chan hostserver.Exit) {
	t.Helper()
	exits = map[string]chan hostserver.Exit{}
	if err := e.Recover(t.Context(), func(s hostserver.Server) func(hostserver.Exit) {
		exited := make(chan hostserver.Exit, 1)
		found, exits[s.Name] = append(found, s), exited
		return func(e hostserver.Exit) { exited <- e }
	}, func(s hostserver.Server, _ hostserver.Exit) { t.Errorf("found %+v over", s) }); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return found, exits
}

func (h host) ready(s hostserver.Server) {
	h.t.Helper()
	WaitReady(h.t, h.Engine, s)
}

// WaitReady returns when s answers at its ReadyPath.
func WaitReady(t *testing.T, e hostserver.Engine, s hostserver.Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	if err := process.WaitReady(ctx, s.Endpoint()+s.ReadyPath); err != nil {
		last := workloadlog.Last(func(emit func(workloadlog.Line) error) error {
			return e.Logs(t.Context(), s.ProjectID, s.Name, "", false, emit)
		})
		t.Fatalf("%s does not answer: %v; last output %q", s.Name, err, last)
	}
}

func answers(s hostserver.Server, path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return process.WaitReady(ctx, s.Endpoint()+path) == nil
}

// WaitExit returns how the server ended, once it did.
func WaitExit(t *testing.T, exited <-chan hostserver.Exit) hostserver.Exit {
	t.Helper()
	select {
	case e := <-exited:
		return e
	case <-time.After(30 * time.Second):
		t.Fatal("no exit")
		return hostserver.Exit{}
	}
}
