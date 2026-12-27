// Package statsapi answers HTTP requests for stored logs, for the handlers
// of the resources that have one (a run's step, a service, a notebook
// server). The handler finds its resource in the project first and says which
// log is its own.
package statsapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/statsstore"
)

// Log names one stored log. The names stay on the server: no response
// carries them.
type Log struct {
	ProjectID string
	RunID     string
	StepName  string
}

// LogLineResponse is the API shape of one log line, in the JSON list and in
// each frame of the log stream. The address of the request says whose line
// it is.
type LogLineResponse struct {
	ID        int64     `json:"id"`
	EventID   string    `json:"event_id,omitempty"`
	ProjectID string    `json:"project_id"`
	Ts        time.Time `json:"ts"`
	Stream    string    `json:"stream"`
	Line      string    `json:"line"`
}

func newLogLineResponse(l statsstore.LogLine) LogLineResponse {
	return LogLineResponse{ID: l.ID, EventID: l.EventID, ProjectID: l.ProjectID, Ts: l.Ts, Stream: l.Stream, Line: l.Line}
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

// ListLogs answers one page of the log, chosen by the request's cursor,
// limit, since, until and search.
func ListLogs(c *gin.Context, stats *statsstore.Store, log Log) {
	query, err := logQueryFromRequest(c, log)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	page, err := stats.Logs.QueryLogs(c.Request.Context(), query)
	if err != nil {
		WriteError(c, err)
		return
	}
	if page.NextCursor != "" {
		c.Header("X-Next-Cursor", page.NextCursor)
	}
	lines := make([]LogLineResponse, 0, len(page.Lines))
	for _, l := range page.Lines {
		lines = append(lines, newLogLineResponse(l))
	}
	c.JSON(http.StatusOK, lines)
}

func logQueryFromRequest(c *gin.Context, log Log) (statsstore.LogQuery, error) {
	query := statsstore.LogQuery{ProjectID: log.ProjectID, RunID: log.RunID, StepName: log.StepName, Cursor: c.Query("cursor"), Search: c.Query("search")}
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return query, fmt.Errorf("limit must be a positive integer")
		}
		query.Limit = limit
	}
	for name, target := range map[string]*time.Time{"since": &query.Since, "until": &query.Until} {
		if value := c.Query(name); value != "" {
			parsed, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				return query, fmt.Errorf("%s must be an RFC3339 timestamp", name)
			}
			*target = parsed
		}
	}
	if !query.Since.IsZero() && !query.Until.IsZero() && query.Since.After(query.Until) {
		return query, fmt.Errorf("since must not be after until")
	}
	return query, nil
}

// StreamLogs sends the log as server-sent events until ended reports that
// nothing writes it any more; the done event carries the status it returns.
func StreamLogs(c *gin.Context, stats *statsstore.Store, log Log, ended func(ctx context.Context) (status string, ended bool)) {
	ctx := c.Request.Context()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	// Written and flushed frame by frame rather than with c.Stream, which
	// needs an http.CloseNotifier the relayed writer does not provide; the
	// request context ends when the client (or the Home's relay) goes away.
	w := c.Writer

	// The resume cursor is the opaque id of the last frame received:
	// EventSource sends it as Last-Event-ID on reconnect, and a new
	// EventSource passes it as ?cursor=.
	cursor := c.GetHeader("Last-Event-ID")
	if cursor == "" {
		cursor = c.Query("cursor")
	}
	base := statsstore.LogQuery{ProjectID: log.ProjectID, RunID: log.RunID, StepName: log.StepName}
	// sendPage writes the next page and returns how many lines it had.
	sendPage := func() (int, error) {
		q := base
		q.Cursor = cursor
		page, err := stats.Logs.QueryLogs(ctx, q)
		if err != nil {
			return 0, err
		}
		for _, l := range page.Lines {
			b, _ := json.Marshal(newLogLineResponse(l))
			cursor = statsstore.CursorForLogQuery(l.ID, base)
			_, _ = fmt.Fprintf(w, "id: %s\ndata: %s\n\n", cursor, b)
		}
		return len(page.Lines), nil
	}
	w.WriteHeader(http.StatusOK)
	w.Flush()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if _, err := sendPage(); err != nil {
			code, message := "stats_backend_unavailable", "statistics backend unavailable"
			if errors.Is(err, statsstore.ErrInvalidCursor) {
				code, message = "invalid_cursor", "invalid statistics cursor"
			}
			payload, _ := json.Marshal(gin.H{"code": code, "message": message, "retryable": true})
			_, _ = fmt.Fprintf(w, "event: stats_error\ndata: %s\n\n", payload)
			w.Flush()
			return
		}

		if status, over := ended(ctx); over {
			// done means everything was sent, however many pages are left.
			for n, err := sendPage(); err == nil && n > 0; n, err = sendPage() {
				w.Flush()
			}
			_, _ = fmt.Fprintf(w, "event: done\ndata: {\"status\":%q}\n\n", status)
			w.Flush()
			return
		}
		w.Flush()
	}
}
