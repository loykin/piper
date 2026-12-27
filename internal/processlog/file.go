// Package processlog keeps and reads the log file a process on this host writes.
package processlog

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/loykin/piper/internal/workloadlog"
)

// The log of a process that runs for long is two files. The process appends to
// the first; what was cut from it last is in `<file>.1`. A position is an offset
// in the first file; a line in `<file>.1` has a negative one, counted back from
// the end of `<file>.1`.

const (
	limitBytes    = 10 << 20
	checkInterval = time.Second
	pollInterval  = 200 * time.Millisecond
	readBytes     = 256 << 10
)

func cutPath(path string) string { return path + ".1" }

// Reset empties the log at path for a new process.
func Reset(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return removeAll(cutPath(path))
}

// Remove deletes the log at path.
func Remove(path string) error { return removeAll(path, cutPath(path)) }

func removeAll(paths ...string) error {
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// KeepUnderLimit cuts the log at path whenever its file is over the limit, the
// first time before it returns, until stop.
func KeepUnderLimit(path string) (stop func()) {
	check := func() {
		if info, err := os.Stat(path); err != nil || info.Size() <= limitBytes {
			return
		}
		if err := cut(path); err != nil {
			slog.Warn("process log: cannot cut", "log_file", path, "err", err)
		}
	}
	check()
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				check()
			}
		}
	}()
	return sync.OnceFunc(func() { close(done) })
}

// cut moves the whole lines in the last limitBytes of the file to `<file>.1`, in
// place of the ones there, and empties the file. Its process has it open for
// appending and goes on at its new end.
func cut(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	r := bufio.NewReader(f)
	if from := info.Size() - limitBytes; from > 0 {
		if _, err := f.Seek(from-1, io.SeekStart); err != nil {
			return err
		}
		if _, err := r.ReadBytes('\n'); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}
	tmp, err := os.OpenFile(cutPath(path)+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, r)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), cutPath(path))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return f.Truncate(0)
}

// Read reads the log at path as workloadlog.Read does. It follows the log while
// running answers true; nil reads what there is now. The cursor is the position
// after the line. The lines have no time, because the process writes them
// itself. The file stays open, so its last lines are read also when it is
// deleted meanwhile.
func Read(ctx context.Context, path, cursor string, running func() bool, emit func(workloadlog.Line) error) error {
	pos, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil {
		pos = math.MinInt64
	}
	r := &lineReader{pos: pos, emit: emit}
	if pos < 0 {
		if err := r.readCut(cutPath(path)); err != nil {
			return err
		}
	}
	var f *os.File
	defer func() { _ = f.Close() }()
	for {
		// Asked before reading, so the last read has the process's last line.
		more := running != nil && running()
		if f == nil {
			if f, err = os.Open(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if f != nil {
			info, err := f.Stat()
			if err != nil {
				return err
			}
			if info.Size() < r.pos { // cut or emptied
				r.pos, r.line = 0, nil
			}
			if err := r.toEnd(f, 0); err != nil {
				return err
			}
		}
		if !more {
			if len(r.line) > 0 {
				return r.send()
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

type lineReader struct {
	pos  int64
	line []byte // what was read of a line, its end last
	emit func(workloadlog.Line) error
}

// readCut reads `<file>.1` on from a negative position, up to position 0.
func (r *lineReader) readCut(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		r.pos = 0
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	r.pos = max(r.pos, -info.Size())
	err = r.toEnd(f, info.Size())
	r.pos = 0
	return err
}

// toEnd reads f from the current position on; position 0 is at byte zero.
func (r *lineReader) toEnd(f *os.File, zero int64) error {
	if _, err := f.Seek(zero+r.pos, io.SeekStart); err != nil {
		return err
	}
	for in := bufio.NewReaderSize(f, readBytes); ; {
		part, err := in.ReadBytes('\n')
		r.line = append(r.line, part...)
		r.pos += int64(len(part))
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err == nil {
			err = r.send()
		}
		if err != nil {
			return err
		}
	}
}

func (r *lineReader) send() error {
	text := string(bytes.TrimSuffix(bytes.TrimSuffix(r.line, []byte("\n")), []byte("\r")))
	r.line = r.line[:0]
	return r.emit(workloadlog.Line{Cursor: strconv.FormatInt(r.pos, 10), Stream: workloadlog.StreamCombined, Text: text})
}
