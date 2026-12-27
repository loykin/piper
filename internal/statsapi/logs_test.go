package statsapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/statsstore"
)

type fakeLogs struct {
	statsstore.LogBackend
	query func(statsstore.LogQuery) (statsstore.LogPage, error)
}

func (f fakeLogs) QueryLogs(_ context.Context, q statsstore.LogQuery) (statsstore.LogPage, error) {
	return f.query(q)
}

var (
	testLog      = Log{ProjectID: "test-proj", RunID: "run-1", StepName: "train"}
	testLogQuery = statsstore.LogQuery{ProjectID: "test-proj", RunID: "run-1", StepName: "train"}
)

// serve mounts both routes for testLog, whose writer has the given status.
func serve(query func(statsstore.LogQuery) (statsstore.LogPage, error), status string, req *http.Request) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	stats := statsstore.NewStore(fakeLogs{query: query}, nil, statsstore.Capabilities{}, nil)
	router := gin.New()
	router.GET("/logs", func(c *gin.Context) { ListLogs(c, stats, testLog) })
	router.GET("/logs/stream", func(c *gin.Context) {
		StreamLogs(c, stats, testLog, func(context.Context) (string, bool) { return status, status != "running" })
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestListLogsReturnsOpaqueNextCursorAndAnArray(t *testing.T) {
	cursor, next := statsstore.CursorForLogQuery(7, testLogQuery), statsstore.CursorForLogQuery(8, testLogQuery)
	rec := serve(func(q statsstore.LogQuery) (statsstore.LogPage, error) {
		if q.Cursor != cursor || q.Limit != 1 || q.ProjectID != "test-proj" {
			t.Fatalf("query = %+v", q)
		}
		return statsstore.LogPage{Lines: []statsstore.LogLine{{ID: 8, RunID: "run-1", StepName: "train"}}, NextCursor: next}, nil
	}, "running", httptest.NewRequest(http.MethodGet, "/logs?cursor="+cursor+"&limit=1", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-Next-Cursor") != next {
		t.Fatalf("status=%d next=%q body=%s", rec.Code, rec.Header().Get("X-Next-Cursor"), rec.Body.String())
	}
	if body := rec.Body.String(); !strings.HasPrefix(body, "[") || strings.Contains(body, "run-1") || strings.Contains(body, "train") {
		t.Fatalf("body = %s, want an array without the log's names", body)
	}
}

func TestListLogsMapsStatsBackendErrorToRetryable503(t *testing.T) {
	rec := serve(func(statsstore.LogQuery) (statsstore.LogPage, error) {
		return statsstore.LogPage{}, fmt.Errorf("clickhouse timed out")
	}, "running", httptest.NewRequest(http.MethodGet, "/logs", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"stats_backend_unavailable"`) || strings.Contains(rec.Body.String(), "clickhouse") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestListLogsAnswersABadQueryWith400(t *testing.T) {
	for _, query := range []string{"limit=0", "limit=x", "since=yesterday", "since=2026-01-02T00:00:00Z&until=2026-01-01T00:00:00Z", "cursor=bad"} {
		rec := serve(func(q statsstore.LogQuery) (statsstore.LogPage, error) {
			_, err := statsstore.LogIDFromCursor(q.Cursor, q)
			return statsstore.LogPage{}, err
		}, "running", httptest.NewRequest(http.MethodGet, "/logs?"+query, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status=%d body=%s", query, rec.Code, rec.Body.String())
		}
	}
}

func TestStreamLogsUsesDistinctStructuredStatsErrorEvent(t *testing.T) {
	rec := serve(func(statsstore.LogQuery) (statsstore.LogPage, error) {
		return statsstore.LogPage{}, fmt.Errorf("backend down\nignored: true")
	}, "running", httptest.NewRequest(http.MethodGet, "/logs/stream", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "event: stats_error\n") || strings.Contains(body, "event: error\n") {
		t.Fatalf("unexpected SSE event: %q", body)
	}
	if !strings.Contains(body, `"code":"stats_backend_unavailable"`) || !strings.Contains(body, `"message":"statistics backend unavailable"`) || strings.Contains(body, `ignored`) {
		t.Fatalf("stats error payload is not structured JSON: %q", body)
	}
}

func TestStreamLogsResumesFromLastEventIDAndEmitsIDs(t *testing.T) {
	resume := statsstore.CursorForLogQuery(42, testLogQuery)
	var firstCursor string
	queries := 0
	req := httptest.NewRequest(http.MethodGet, "/logs/stream", nil)
	req.Header.Set("Last-Event-ID", resume)
	rec := serve(func(q statsstore.LogQuery) (statsstore.LogPage, error) {
		queries++
		if queries == 1 {
			firstCursor = q.Cursor
			return statsstore.LogPage{Lines: []statsstore.LogLine{{ID: 43, Line: "next"}}}, nil
		}
		return statsstore.LogPage{}, nil
	}, "success", req)
	if firstCursor != resume {
		t.Fatalf("first cursor = %q, want the Last-Event-ID %q", firstCursor, resume)
	}
	if !strings.Contains(rec.Body.String(), "id: "+statsstore.CursorForLogQuery(43, testLogQuery)+"\ndata:") {
		t.Fatalf("SSE log frame has no resume ID: %q", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "event: done\ndata: {\"status\":\"success\"}") {
		t.Fatalf("SSE stream did not end with done: %q", rec.Body.String())
	}
}

// done comes after every stored line, not after a fixed number of pages: the
// last lines are the ones that say why something failed.
func TestStreamLogsSendsEveryPageBeforeDone(t *testing.T) {
	const pages = 5
	rec := serve(func(q statsstore.LogQuery) (statsstore.LogPage, error) {
		after, err := statsstore.LogIDFromCursor(q.Cursor, q)
		if err != nil || after == pages {
			return statsstore.LogPage{}, err
		}
		return statsstore.LogPage{Lines: []statsstore.LogLine{{ID: after + 1, Line: fmt.Sprintf("line-%d", after+1)}}}, nil
	}, "failed", httptest.NewRequest(http.MethodGet, "/logs/stream", nil))
	body := rec.Body.String()
	last, done := strings.Index(body, "line-5"), strings.Index(body, "event: done")
	if last < 0 || done < last {
		t.Fatalf("stream = %q, want line-5 before done", body)
	}
}
