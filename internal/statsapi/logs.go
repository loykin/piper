// Package statsapi answers HTTP requests for logs, for the handlers of the
// resources that have one: a run's step, a service and a notebook server. The
// handler finds its resource in the project first and says how its log is read.
package statsapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/statsstore"
)

// LogLineResponse is the API shape of one line in the log stream. A line has no
// time where its source has none.
type LogLineResponse struct {
	Ts     time.Time `json:"ts,omitzero"`
	Stream string    `json:"stream"`
	Line   string    `json:"line"`
}

// WriteError answers a failed statistics query: the caller's cursor is a 400,
// anything else means the backend is unavailable.
func WriteError(c *gin.Context, err error) {
	if errors.Is(err, statsstore.ErrInvalidCursor) {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusServiceUnavailable, httpx.ErrorResponse{Error: "statistics backend unavailable", Code: "stats_backend_unavailable", Retryable: true})
}

// startEvents begins a stream of server-sent events and returns the resume
// cursor, the opaque id of the last frame received: EventSource sends it as
// Last-Event-ID on reconnect, and a new EventSource passes it as ?cursor=.
//
// Events are written and flushed directly rather than with c.Stream, which needs
// an http.CloseNotifier the relayed writer does not provide; the request context
// ends when the client (or the Home's relay) goes away.
func startEvents(c *gin.Context) (cursor string) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()
	if cursor = c.GetHeader("Last-Event-ID"); cursor == "" {
		cursor = c.Query("cursor")
	}
	return cursor
}

func sendFrame(w gin.ResponseWriter, cursor string, line []byte) {
	_, _ = fmt.Fprintf(w, "id: %s\ndata: %s\n\n", cursor, line)
}

// sendReset tells the client to drop the lines it has: the whole log follows.
func sendReset(w gin.ResponseWriter) {
	_, _ = io.WriteString(w, "event: reset\ndata: {}\n\n")
}

func sendError(w gin.ResponseWriter, code, message string) {
	payload, _ := json.Marshal(gin.H{"code": code, "message": message, "retryable": true})
	_, _ = fmt.Fprintf(w, "event: stats_error\ndata: %s\n\n", payload)
	w.Flush()
}

func sendDone(w gin.ResponseWriter, status string) {
	_, _ = fmt.Fprintf(w, "event: done\ndata: {\"status\":%q}\n\n", status)
	w.Flush()
}
