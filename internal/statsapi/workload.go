package statsapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/workloadlog"
)

const (
	// flushInterval gathers the lines that arrive together into one write.
	flushInterval = 100 * time.Millisecond
	// rereadPause is how long after a log's source ended it is read again
	// while its workload is still active.
	rereadPause = time.Second

	logUnavailable = "the log cannot be read now"
)

// ServeWorkloadLog answers the whole log there is now, as plain text.
func ServeWorkloadLog(c *gin.Context, read workloadlog.Read) {
	c.Header("Content-Type", "text/plain; charset=utf-8")
	err := read(c.Request.Context(), "", false, func(l workloadlog.Line) error {
		_, err := io.WriteString(c.Writer, l.Text+"\n")
		return err
	})
	switch {
	case err == nil:
		c.Status(http.StatusOK)
	case c.Request.Context().Err() != nil: // nobody is waiting for the answer
	default:
		slog.Warn("workload log: read failed", "path", c.Request.URL.Path, "err", err)
		if !c.Writer.Written() {
			c.Header("Content-Type", "")
			c.JSON(http.StatusServiceUnavailable, httpx.ErrorResponse{Error: logUnavailable, Code: "log_unavailable", Retryable: true})
		}
	}
}

// WorkloadState is what a stream needs to know of the workload between two reads
// of its log.
type WorkloadState struct {
	Read   workloadlog.Read // nil: nothing to read
	Status string
	Ended  bool // nothing writes the log any more
	// Stored means Read reads a stored file, whose lines have other cursors than
	// the live log's. It is sent whole, in place of what the client has.
	Stored bool
}

// StreamWorkloadLog sends the log as server-sent events. While the workload is
// active it reads on from the last line whenever the source ends; then it sends
// done with the workload's status.
func StreamWorkloadLog(c *gin.Context, state func(ctx context.Context) WorkloadState) {
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	cursor := startEvents(c)
	for {
		// Asked before reading, so the last read has the last line.
		now := state(ctx)
		if now.Stored && cursor != "" {
			sendReset(c.Writer)
			cursor = ""
		}
		if now.Read != nil {
			if err := sendLines(ctx, c.Writer, now.Read, &cursor, !now.Ended); err != nil {
				if ctx.Err() == nil {
					slog.Warn("workload log: read failed", "path", c.Request.URL.Path, "err", err)
					sendError(c.Writer, "log_unavailable", logUnavailable)
				}
				return
			}
		}
		if now.Ended {
			sendDone(c.Writer, now.Status)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(rereadPause):
		}
	}
}

// sendLines sends the lines after cursor, which it moves on.
func sendLines(ctx context.Context, w gin.ResponseWriter, read workloadlog.Read, cursor *string, follow bool) error {
	from := *cursor
	lines := make(chan workloadlog.Line, 256)
	var readErr error
	go func() {
		defer close(lines)
		readErr = read(ctx, from, follow, func(l workloadlog.Line) error {
			select {
			case lines <- l:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	unsent := false
	for {
		select {
		case l, more := <-lines:
			if !more {
				w.Flush()
				return readErr
			}
			b, _ := json.Marshal(LogLineResponse{Ts: l.Ts, Stream: l.Stream, Line: l.Text})
			sendFrame(w, l.Cursor, b)
			*cursor = l.Cursor
			unsent = true
		case <-ticker.C:
			if unsent {
				w.Flush()
				unsent = false
			}
		}
	}
}
