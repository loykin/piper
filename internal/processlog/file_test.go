package processlog

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loykin/piper/internal/workloadlog"
	"github.com/loykin/piper/internal/workloadlog/logtest"
)

func appendText(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func newLog(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "logs", "p.log")
	if err := Reset(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// read returns the lines after cursor and the cursor of the last one.
func read(t *testing.T, path, cursor string) ([]string, string) {
	t.Helper()
	var lines []string
	if err := Read(t.Context(), path, cursor, nil, func(l workloadlog.Line) error {
		if !l.Ts.IsZero() {
			t.Errorf("line %q has a time", l.Text)
		}
		lines, cursor = append(lines, l.Text), l.Cursor
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return lines, cursor
}

func TestReadContract(t *testing.T) {
	logtest.RunContract(t, func(t *testing.T) logtest.Workload {
		path := newLog(t)
		var ended atomic.Bool
		return logtest.Workload{
			Print: func(text string) { appendText(t, path, text) },
			Break: func() {
				if err := cut(path); err != nil {
					t.Error(err)
				}
			},
			End: func() { ended.Store(true) },
			Read: func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
				var running func() bool
				if follow {
					running = func() bool { return !ended.Load() }
				}
				return Read(ctx, path, cursor, running, emit)
			},
		}
	})
}

func size(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// The file is cut at the first look and while it grows. What was cut last stays
// readable, from a line's start on, and a cursor in it goes on.
func TestKeepUnderLimit(t *testing.T) {
	path := newLog(t)
	fill := func(mark string) string {
		return strings.Repeat(mark+strings.Repeat(".", 1022)+"\n", limitBytes/1024+1)
	}
	appendText(t, path, "first\n"+fill("a"))
	stop := KeepUnderLimit(path)
	defer stop()
	if n := size(t, path); n != 0 {
		t.Fatalf("file has %d bytes after the first look, want 0", n)
	}
	appendText(t, path, "next\n")
	lines, cursor := read(t, path, "")
	if n := limitBytes / 1024; len(lines) != n+1 || lines[n] != "next" ||
		slices.ContainsFunc(lines[:n], func(l string) bool { return len(l) != 1023 }) {
		t.Fatalf("%d lines, want the %d whole ones that were kept and the next", len(lines), limitBytes/1024)
	}
	if again, _ := read(t, path, "-2048"); len(again) != 3 {
		t.Fatalf("%d lines after a cursor in the cut part, want 3", len(again))
	}

	appendText(t, path, fill("b"))
	for deadline := time.Now().Add(10 * checkInterval); size(t, path) != 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the file was not cut while it grew")
		}
	}
	if n := size(t, cutPath(path)); n > limitBytes {
		t.Fatalf("%s has %d bytes", cutPath(path), n)
	}
	appendText(t, path, "z\n")
	if lines, _ = read(t, path, cursor); !slices.Equal(lines, []string{"z"}) {
		t.Fatalf("%d lines after a cursor from before the cut, want the file's own", len(lines))
	}
}

// A new process's log starts empty, and a reader of the previous one reads it
// from its start.
func TestResetAndRemove(t *testing.T) {
	path := newLog(t)
	appendText(t, path, "old one\n")
	if err := cut(path); err != nil {
		t.Fatal(err)
	}
	appendText(t, path, "old two\n")
	_, cursor := read(t, path, "")
	if err := Reset(path); err != nil {
		t.Fatal(err)
	}
	appendText(t, path, "new\n")
	for _, from := range []string{"", cursor} {
		if lines, _ := read(t, path, from); !slices.Equal(lines, []string{"new"}) {
			t.Fatalf("lines after %q = %q, want only the new process's", from, lines)
		}
	}
	for range 2 {
		if err := Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if lines, _ := read(t, path, ""); len(lines) != 0 {
		t.Fatalf("a removed log has lines: %q", lines)
	}
}

// Whoever follows gets the last lines of a file that is deleted under it.
func TestReadToTheEndOfADeletedFile(t *testing.T) {
	path := newLog(t)
	appendText(t, path, "one\n")
	var running atomic.Bool
	running.Store(true)
	var lines []string
	if err := Read(t.Context(), path, "", running.Load, func(l workloadlog.Line) error {
		if lines = append(lines, l.Text); l.Text == "one" {
			appendText(t, path, "two\nthree\n")
			running.Store(false)
			return Remove(path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lines, []string{"one", "two", "three"}) {
		t.Fatalf("lines = %q", lines)
	}
}
