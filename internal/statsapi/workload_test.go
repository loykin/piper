package statsapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/workloadlog"
)

// numbered is a log of n lines whose cursors are their numbers.
func numbered(n int) workloadlog.Read {
	return func(_ context.Context, cursor string, _ bool, emit func(workloadlog.Line) error) error {
		from, _ := strconv.Atoi(cursor)
		for i := from + 1; i <= n; i++ {
			if err := emit(workloadlog.Line{Cursor: strconv.Itoa(i), Stream: workloadlog.StreamCombined, Text: fmt.Sprintf("line-%d", i)}); err != nil {
				return err
			}
		}
		return nil
	}
}

func failing(context.Context, string, bool, func(workloadlog.Line) error) error {
	return errors.New("dial tcp 10.0.0.1: refused")
}

func serveWorkload(read workloadlog.Read, state func() WorkloadState, req *http.Request) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/logs", func(c *gin.Context) { ServeWorkloadLog(c, read) })
	router.GET("/logs/stream", func(c *gin.Context) {
		StreamWorkloadLog(c, func(context.Context) WorkloadState { return state() })
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestServeWorkloadLogAnswersTheWholeLogAsText(t *testing.T) {
	rec := serveWorkload(numbered(2), nil, httptest.NewRequest(http.MethodGet, "/logs", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "line-1\nline-2\n" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("%d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	rec = serveWorkload(failing, nil, httptest.NewRequest(http.MethodGet, "/logs", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"log_unavailable"`) ||
		strings.Contains(rec.Body.String(), "10.0.0.1") || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("failed read: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// While the workload is active the log is read on from the last line whenever
// its source ends; every line comes once, before done.
func TestStreamWorkloadLogReadsOnUntilTheWorkloadEnds(t *testing.T) {
	asked := 0
	rec := serveWorkload(nil, func() WorkloadState {
		asked++
		return WorkloadState{Read: numbered(20000 * asked), Status: map[int]string{1: "running", 2: "failed"}[asked], Ended: asked == 2}
	}, httptest.NewRequest(http.MethodGet, "/logs/stream", nil))
	body := rec.Body.String()
	if n := strings.Count(body, "\ndata: {\"stream\""); n != 40000 {
		t.Fatalf("%d lines, want 40000 once each", n)
	}
	if !strings.HasSuffix(body, "id: 40000\ndata: {\"stream\":\"combined\",\"line\":\"line-40000\"}\n\nevent: done\ndata: {\"status\":\"failed\"}\n\n") {
		t.Fatalf("the stream ends with %q", body[max(0, len(body)-200):])
	}
}

func TestStreamWorkloadLogResumesAfterACursor(t *testing.T) {
	byHeader := httptest.NewRequest(http.MethodGet, "/logs/stream", nil)
	byHeader.Header.Set("Last-Event-ID", "2")
	for _, req := range []*http.Request{byHeader, httptest.NewRequest(http.MethodGet, "/logs/stream?cursor=2", nil)} {
		rec := serveWorkload(nil, func() WorkloadState { return WorkloadState{Read: numbered(3), Ended: true} }, req)
		if body := rec.Body.String(); strings.Contains(body, "line-2") || !strings.Contains(body, "id: 3\n") {
			t.Fatalf("stream = %q, want it to go on after line 2", body)
		}
	}
}

// A stored file replaces what the client read live: its lines have other cursors.
func TestStreamWorkloadLogSendsAStoredLogWhole(t *testing.T) {
	const stored = "id: stored\ndata: {\"stream\":\"stdout\",\"line\":\"all\"}\n\nevent: done\ndata: {\"status\":\"done\"}\n\n"
	state := func() WorkloadState {
		return WorkloadState{Read: func(_ context.Context, cursor string, _ bool, emit func(workloadlog.Line) error) error {
			return emit(workloadlog.Line{Cursor: "stored" + cursor, Stream: workloadlog.StreamStdout, Text: "all"})
		}, Status: "done", Ended: true, Stored: true}
	}
	for query, want := range map[string]string{"": stored, "?cursor=2": "event: reset\ndata: {}\n\n" + stored} {
		rec := serveWorkload(nil, state, httptest.NewRequest(http.MethodGet, "/logs/stream"+query, nil))
		if got := rec.Body.String(); got != want {
			t.Errorf("stream%s = %q, want %q", query, got, want)
		}
	}
}

func TestStreamWorkloadLogReportsAFailedRead(t *testing.T) {
	rec := serveWorkload(nil, func() WorkloadState { return WorkloadState{Read: failing} }, httptest.NewRequest(http.MethodGet, "/logs/stream", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "event: stats_error\n") || !strings.Contains(body, `"code":"log_unavailable"`) || strings.Contains(body, "10.0.0.1") || strings.Contains(body, "event: done") {
		t.Fatalf("stream = %q", body)
	}
}

// A line is sent while its source stays open, and the read ends when the client
// goes away.
func TestStreamWorkloadLogSendsWhileItFollows(t *testing.T) {
	ended := make(chan struct{})
	read := func(ctx context.Context, _ string, follow bool, emit func(workloadlog.Line) error) error {
		defer close(ended)
		if err := emit(workloadlog.Line{Cursor: "1", Text: "hello"}); err != nil || !follow {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/logs/stream", func(c *gin.Context) {
		StreamWorkloadLog(c, func(context.Context) WorkloadState { return WorkloadState{Read: read} })
	})
	server := httptest.NewServer(router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/logs/stream", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if first, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || first != "id: 1\n" {
		t.Fatalf("first line = %q, %v", first, err)
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the read goes on without a client")
	}
}
