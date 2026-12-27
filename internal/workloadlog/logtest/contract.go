// Package logtest has the contract test of the workload log readers, one per
// runtime, and the log a fake runtime keeps for it.
package logtest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/workloadlog"
)

// Workload is one running workload and the reader of its log.
type Workload struct {
	Print func(text string) // as the program writes it, line ends included
	Break func()            // disturbs a read that follows, while the workload runs
	End   func()
	Read  workloadlog.Read
}

// RunContract verifies what every reader must do. start runs a new workload.
func RunContract(t *testing.T, start func(t *testing.T) Workload) {
	t.Run("every line once and in order", func(t *testing.T) {
		w := start(t)
		var want []string
		for i := range 20000 {
			want = append(want, fmt.Sprintf("line %d", i))
		}
		want = append(want, "", strings.Repeat("x", 1<<20), "after")
		f := follow(t, w, "")
		w.Print(strings.Join(want, "\n"))
		w.Print("\n")
		f.wait(len(want))
		w.Print("no line end")
		w.End()
		f.end(append(want, "no line end"))
		equal(t, texts(readNow(t, w, "")), append(want, "no line end"))
	})
	t.Run("goes on after a cursor", func(t *testing.T) {
		w := start(t)
		w.Print("one\ntwo\nthree\n")
		lines := readNow(t, w, "")
		equal(t, texts(lines), []string{"one", "two", "three"})
		equal(t, texts(readNow(t, w, lines[0].Cursor)), []string{"two", "three"})
		if again := readNow(t, w, lines[2].Cursor); len(again) != 0 {
			t.Fatalf("after the last line: %q", texts(again))
		}
		f := follow(t, w, lines[2].Cursor)
		w.Print("four\n")
		w.End()
		f.end([]string{"four"})
	})
	t.Run("goes on when its source is disturbed", func(t *testing.T) {
		w := start(t)
		f := follow(t, w, "")
		w.Print("before\n")
		f.wait(1)
		w.Break()
		w.Print("after\n")
		f.wait(2)
		w.End()
		f.end([]string{"before", "after"})
	})
	t.Run("ends with its caller", func(t *testing.T) {
		w := start(t)
		defer w.End()
		w.Print("one\n")
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- w.Read(ctx, "", true, func(workloadlog.Line) error { cancel(); return nil }) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the read did not end with its context")
		}
	})
}

type follower struct {
	t     *testing.T
	mu    sync.Mutex
	lines []workloadlog.Line
	stop  chan struct{}
	done  chan struct{}
}

// follow reads on from the last cursor whenever the source ends, as the log
// stream does while a workload is active.
func follow(t *testing.T, w Workload, cursor string) *follower {
	f := &follower{t: t, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(f.done)
		for more := true; more; {
			select {
			case <-f.stop:
				more = false
			case <-time.After(10 * time.Millisecond):
			}
			if err := w.Read(t.Context(), cursor, more, func(l workloadlog.Line) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.lines, cursor = append(f.lines, l), l.Cursor
				return nil
			}); err != nil {
				t.Errorf("read: %v", err)
				return
			}
		}
	}()
	return f
}

func (f *follower) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return texts(f.lines)
}

func (f *follower) wait(n int) {
	f.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(f.got()) < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("got %d lines, want %d", len(f.got()), n)
		}
	}
}

func (f *follower) end(want []string) {
	f.t.Helper()
	close(f.stop)
	<-f.done
	equal(f.t, f.got(), want)
}

func readNow(t *testing.T, w Workload, cursor string) []workloadlog.Line {
	t.Helper()
	var lines []workloadlog.Line
	if err := w.Read(t.Context(), cursor, false, func(l workloadlog.Line) error {
		lines = append(lines, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return lines
}

func texts(lines []workloadlog.Line) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l.Text)
	}
	return out
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("line %d = %.80q, want %.80q (%d lines, want %d)", i, got[i], want[i], len(got), len(want))
		}
	}
	t.Fatalf("got %d lines, want %d", len(got), len(want))
}
