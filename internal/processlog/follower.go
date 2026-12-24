// Package processlog reads the log file a process on this host writes.
package processlog

import (
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/loykin/freader"

	"github.com/loykin/piper/internal/logsink"
)

const (
	pollInterval = 200 * time.Millisecond
	batchLines   = 256
)

// Follow delivers the complete lines of the file at path, from the byte offset
// on, as they are written. offset passed to deliver is where the next batch
// starts: the caller keeps it to follow the same file again later. Lines whose
// delivery fails are read again on the next pass, so the file is the buffer.
// Empty lines are skipped.
//
// stop reads what is left in the file and returns once it is delivered; it is
// safe to call more than once. The file must exist.
func Follow(path string, offset int64, deliver func(lines []string, offset int64) error) (stop func(), err error) {
	id, err := freader.GetFileIDFromPath(path)
	if err != nil {
		return nil, err
	}
	tracker := freader.NewFileTracker()
	tracker.Add(id, path, freader.FingerprintStrategyDeviceAndInode, 0)
	reader := &freader.TailReader{FileId: id, Offset: offset, Separator: "\n", FileManager: tracker}

	stopCh, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := readNew(reader, deliver); err != nil {
					slog.Debug("process log: read failed", "log_file", path, "err", err)
				}
			case <-stopCh:
				if err := readNew(reader, deliver); err != nil && !os.IsNotExist(err) {
					slog.Warn("process log: last lines not delivered", "log_file", path, "err", err)
				}
				return
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(stopCh) })
		<-done
	}, nil
}

// readNew delivers everything written since reader.Offset. While the callback
// runs, reader.Offset is still the start of the line it was given.
func readNew(reader *freader.TailReader, deliver func([]string, int64) error) error {
	delivered := reader.Offset
	var batch []string
	var failed error
	flush := func() {
		if failed != nil || len(batch) == 0 {
			return
		}
		if failed = deliver(batch, reader.Offset); failed == nil {
			delivered = reader.Offset
		}
		batch = nil
	}
	err := reader.ReadOnce(func(line string) {
		if len(batch) == batchLines {
			flush()
		}
		if failed == nil {
			batch = append(batch, line)
		}
	})
	flush()
	if failed != nil {
		reader.Offset = delivered
		return failed
	}
	return err
}

// FollowToSink follows a log file from its start and appends its lines to
// sink. The returned stop is Follow's.
func FollowToSink(path, runID, stepName string, sink logsink.LogSink) func() {
	stop, err := Follow(path, 0, func(lines []string, _ int64) error {
		now := time.Now().UTC()
		for _, line := range lines {
			sink.Append(runID, stepName, logsink.StreamCombined, line, now)
		}
		return nil
	})
	if err != nil {
		slog.Warn("process log: cannot follow", "log_file", path, "err", err)
		return func() {}
	}
	return stop
}
