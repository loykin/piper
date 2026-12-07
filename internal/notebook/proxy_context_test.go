package notebook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// plainResponseWriter is only an http.ResponseWriter, like the Member
// tunnel's stream writer: no http.CloseNotifier.
type plainResponseWriter struct{ *httptest.ResponseRecorder }

func (w plainResponseWriter) Header() http.Header         { return w.ResponseRecorder.Header() }
func (w plainResponseWriter) Write(p []byte) (int, error) { return w.ResponseRecorder.Write(p) }
func (w plainResponseWriter) WriteHeader(code int)        { w.ResponseRecorder.WriteHeader(code) }

// TestProxyNotebookFollowsRequestContext: the upstream request carries the
// client request's context, so the proxy works on a ResponseWriter without
// CloseNotify (a request relayed to a remote Member) and the upstream
// request ends when the client goes away.
func TestProxyNotebookFollowsRequestContext(t *testing.T) {
	upstreamDone := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("wait") == "" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(upstreamDone)
	}))
	defer upstream.Close()
	router := notebookProxyRouter(t, upstream.URL)

	// A relayed request carries the stream's context, which can be canceled.
	streamCtx, endStream := context.WithCancel(context.Background())
	defer endStream()
	w := plainResponseWriter{httptest.NewRecorder()}
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/projects/proj/notebooks/nb/proxy/api/status", nil).WithContext(streamCtx))
	if w.Code != http.StatusOK {
		t.Fatalf("proxy on a writer without CloseNotify = %d %s, want 200", w.Code, w.Body.String())
	}

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		req := httptest.NewRequest(http.MethodGet, "/projects/proj/notebooks/nb/proxy/api/events?wait=1", nil).WithContext(ctx)
		router.ServeHTTP(plainResponseWriter{httptest.NewRecorder()}, req)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-upstreamDone:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request still open after the client request was canceled")
	}
	<-served
}
