package process

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/loykin/piper/internal/hostserver"
	"github.com/loykin/piper/internal/hostserver/enginetest"
	processinfra "github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/workloadlog"
)

// shell runs script as it is: the supervisor expands $NAME in a command, once.
func shell(script string) processinfra.ProcessSpec {
	return processinfra.ProcessSpec{Command: []string{"sh", "-c", "$SCRIPT"}, Env: map[string]string{"SCRIPT": script, "LISTEN_HOST": "127.0.0.1"}}
}

func TestContract(t *testing.T) {
	dirs := map[*testing.T]string{}
	enginetest.RunContract(t, func(t *testing.T, kind string) enginetest.Opened {
		if dirs[t] == "" {
			dirs[t] = t.TempDir()
		}
		e := New(filepath.Join(dirs[t], kind))
		return enginetest.Opened{Engine: e, Run: func(ctx context.Context, s hostserver.Server, script string, onExit func(hostserver.Exit)) error {
			return e.Run(ctx, s, shell(script), onExit)
		}}
	})
}

var demo = hostserver.Server{ProjectID: "p", Name: "s", Port: 18080, ReadyPath: "/"}

// waitFor polls until ok.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return info.Size()
}

// A process that nobody watched is over, however it ended, and its meta file goes.
func TestRecoverOfADeadProcess(t *testing.T) {
	e := New(t.TempDir())
	if err := os.WriteFile(e.file(demo.ID(), metaExt), []byte(`{"project_id":"p","name":"s","port":18080,"ready_path":"/"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// It grew while Piper was down.
	if err := os.WriteFile(e.file(demo.ID(), ".log"), bytes.Repeat([]byte("0123456789\n"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.file("p__broken", metaExt), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	over := map[hostserver.Server]hostserver.Exit{}
	if err := e.Recover(t.Context(), func(s hostserver.Server) func(hostserver.Exit) {
		t.Fatalf("found %+v", s)
		return nil
	}, func(s hostserver.Server, exit hostserver.Exit) { over[s] = exit }); err != nil {
		t.Fatal(err)
	}
	if exit, found := over[demo]; !found || len(over) != 1 || exit != (hostserver.Exit{}) {
		t.Fatalf("over = %+v", over)
	}
	if n := fileSize(e.file(demo.ID(), ".log")); n != 0 {
		t.Fatalf("the log has %d bytes", n)
	}
	if left, _ := filepath.Glob(filepath.Join(e.dir, "*"+metaExt)); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// The log stays after the end until the next start, which has a fresh one, or
// until it is removed.
func TestLogStaysUntilTheNextStart(t *testing.T) {
	e := New(t.TempDir())
	for _, text := range []string{"one", "two"} {
		exited := make(chan struct{})
		if err := e.Run(t.Context(), demo, shell("echo "+text+"; exit 3"), func(hostserver.Exit) { close(exited) }); err != nil {
			t.Fatal(err)
		}
		select {
		case <-exited:
		case <-time.After(15 * time.Second):
			t.Fatal("no exit")
		}
		var got []string
		if err := e.Logs(t.Context(), "p", "s", "", true, func(l workloadlog.Line) error {
			got = append(got, l.Text)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []string{text}) {
			t.Fatalf("log = %q, want %q", got, text)
		}
	}
	if err := e.RemoveLog("p", "s"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(e.dir, "*.log*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// The process goes on at the new end of a file that was cut under it.
func TestLogFileStaysUnderItsLimit(t *testing.T) {
	e := New(t.TempDir())
	if err := e.Run(t.Context(), demo, shell("yes 0123456789 | head -c 11000000; while :; do echo alive; sleep 0.1; done"), func(hostserver.Exit) {}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Stop(context.Background(), "p", "s") })
	file := e.file(demo.ID(), ".log")
	waitFor(t, "the cut", func() bool { return fileSize(file+".1") > 1<<20 })
	waitFor(t, "lines after the cut", func() bool { return fileSize(file) > 0 })
	if n := fileSize(file); n > 1<<20 {
		t.Fatalf("the file has %d bytes after the cut", n)
	}
}
