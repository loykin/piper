package processlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

type captureSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *captureSink) Append(_, _, _, line string, _ time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, line)
}
func (s *captureSink) Stop() {}
func (s *captureSink) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

func TestFollowToSinkCollectsLinesAndStopIsIdempotent(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "proc.log")
	if err := os.WriteFile(logFile, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sink := &captureSink{}
	stop := FollowToSink(logFile, "nb:test", "runtime", sink)
	deadline := time.Now().Add(5 * time.Second)
	for len(sink.snapshot()) < 3 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	stop()
	got := sink.snapshot()
	if len(got) < 3 {
		t.Fatalf("collected %d lines, want 3; got %v", len(got), got)
	}
}

func TestFollowToSinkCollectsAppendedLines(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "append.log")
	f, err := os.Create(logFile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sink := &captureSink{}
	stop := FollowToSink(logFile, "nb:append", "runtime", sink)
	defer stop()
	if _, err := f.WriteString("first\nsecond\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(sink.snapshot()) < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := sink.snapshot(); len(got) < 2 {
		t.Fatalf("collected %d lines, want at least 2; got %v", len(got), got)
	}
}

func TestFollowToSinkMissingFileDoesNotPanic(t *testing.T) {
	stop := FollowToSink(filepath.Join(t.TempDir(), "missing.log"), "nb:x", "runtime", &captureSink{})
	stop()
	stop()
}

func appendLines(t *testing.T, path string, from, to int) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for i := from; i < to; i++ {
		_, _ = fmt.Fprintf(f, "line %d\n", i)
	}
}

// Lines written right before stop are delivered, a second follow continues at
// the kept offset, and a failed delivery is repeated instead of dropped.
func TestFollowLosesAndRepeatsNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "step.log")
	appendLines(t, path, 0, 0)
	var got []string
	var offset int64
	calls := 0
	deliver := func(lines []string, next int64) error {
		if calls++; calls == 2 {
			return errors.New("store unavailable")
		}
		got, offset = append(got, lines...), next
		return nil
	}
	for round, last := range []int{1000, 3000} {
		stop, err := Follow(path, offset, deliver)
		if err != nil {
			t.Fatal(err)
		}
		appendLines(t, path, round*1500, last-500)
		time.Sleep(3 * pollInterval)
		appendLines(t, path, last-500, last)
		stop()
		appendLines(t, path, last, last+500) // nobody follows
	}
	var want []string
	for i := range 3000 {
		want = append(want, fmt.Sprintf("line %d", i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %d lines, want lines 0..2999 once and in order", len(got))
	}
}
