// Package logsink batches the log lines of the runtimes on their way to the
// log store.
package logsink

import (
	"log/slog"
	"sync"
	"time"
)

// Log streams, the values a log line's stream takes: a process's stdout or
// stderr, or combined when the source (a container log, a process log
// file) interleaves both.
const (
	StreamStdout   = "stdout"
	StreamStderr   = "stderr"
	StreamCombined = "combined"
)

// A service's and a notebook server's lines are stored under a run id of
// their own, no real run's, and one step name. A name has one log across its
// deployments and starts.

// RuntimeStep is the step name of service and notebook server lines.
const RuntimeStep = "runtime"

// ServiceRunID is the run id of the lines of service name.
func ServiceRunID(name string) string { return "svc:" + name }

// NotebookRunID is the run id of the lines of notebook server name.
func NotebookRunID(name string) string { return "nb:" + name }

// LogSink receives log lines collected from a running process and hands them
// to the Store. Append is non-blocking; Stop flushes any buffered lines and
// waits for the background goroutine to exit.
type LogSink interface {
	Append(runID, stepName, stream, line string, ts time.Time)
	Stop()
}

// Store writes log lines to the installation's log store
// (internal/execplane's logStore).
type Store interface {
	AppendLog(LogBatch) error
}

// LogBatch is a group of lines of one step, service or notebook.
type LogBatch struct {
	ProjectID string
	RunID     string
	StepName  string
	Lines     []LogLine
}

// LogLine is a single log entry within a LogBatch.
type LogLine struct {
	Stream string
	Text   string
	Ts     time.Time
}

type pendingLine struct {
	runID    string
	stepName string
	stream   string
	text     string
	ts       time.Time
}

// BufferedLogSink buffers log lines and hands them to the Store.
// Lines are flushed every 500 ms or when the internal buffer reaches 256 lines.
type BufferedLogSink struct {
	projectID string
	store     Store
	ch        chan pendingLine
	stopOnce  sync.Once
	stopCh    chan struct{}
	wg        sync.WaitGroup
}

const (
	logSinkBufSize       = 512
	logSinkBatchSize     = 256
	logSinkFlushInterval = 500 * time.Millisecond
)

// NewBufferedLogSink creates a BufferedLogSink and starts its background flush goroutine.
func NewBufferedLogSink(projectID string, store Store) *BufferedLogSink {
	s := &BufferedLogSink{
		projectID: projectID,
		store:     store,
		ch:        make(chan pendingLine, logSinkBufSize),
		stopCh:    make(chan struct{}),
	}
	s.wg.Add(1)
	go s.run()
	return s
}

// Append enqueues a log line. Drops the line if the internal
// channel is full to avoid blocking the caller.
func (s *BufferedLogSink) Append(runID, stepName, stream, line string, ts time.Time) {
	select {
	case s.ch <- pendingLine{runID: runID, stepName: stepName, stream: stream, text: line, ts: ts}:
	default:
		slog.Debug("logsink: buffer full, dropping line", "run_id", runID)
	}
}

// Stop signals the background goroutine to flush remaining lines and waits
// for it to finish. Safe to call more than once.
func (s *BufferedLogSink) Stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
	s.wg.Wait()
}

func (s *BufferedLogSink) run() {
	defer s.wg.Done()

	ticker := time.NewTicker(logSinkFlushInterval)
	defer ticker.Stop()

	var buf []pendingLine

	flush := func() {
		if len(buf) == 0 {
			return
		}
		s.write(buf)
		buf = buf[:0]
	}

	for {
		select {
		case line := <-s.ch:
			buf = append(buf, line)
			if len(buf) >= logSinkBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-s.stopCh:
			// Drain remaining lines before exiting.
			for {
				select {
				case line := <-s.ch:
					buf = append(buf, line)
				default:
					flush()
					return
				}
			}
		}
	}
}

// write groups lines by (runID, stepName) and appends one batch per group.
func (s *BufferedLogSink) write(lines []pendingLine) {
	type key struct{ runID, stepName string }
	groups := make(map[key][]LogLine, 2)
	for _, l := range lines {
		k := key{l.runID, l.stepName}
		groups[k] = append(groups[k], LogLine{Stream: l.stream, Text: l.text, Ts: l.ts})
	}
	for k, ll := range groups {
		batch := LogBatch{
			ProjectID: s.projectID,
			RunID:     k.runID,
			StepName:  k.stepName,
			Lines:     ll,
		}
		if err := s.store.AppendLog(batch); err != nil {
			slog.Debug("logsink: append failed", "run_id", k.runID, "err", err)
		}
	}
}
