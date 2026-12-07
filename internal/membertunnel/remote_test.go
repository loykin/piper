package membertunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// A receiver queues at most streamWindow bytes per stream; a frame beyond
// it fails that stream (after the frames already queued) instead of
// growing the queue, and never blocks the recv loop.
func TestFrameQueueRefusesDataBeyondTheWindow(t *testing.T) {
	stream := newTunnelStream()
	frame := bytes.Repeat([]byte("x"), streamFrameSize)
	for sent := 0; sent < streamWindow; sent += len(frame) {
		stream.deliver(&agentpb.MemberHTTPStreamData{StreamId: "s", Data: frame})
	}
	done := make(chan struct{})
	go func() {
		stream.deliver(&agentpb.MemberHTTPStreamData{StreamId: "s", Data: []byte("overflow")})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("an overrunning frame blocked the recv loop")
	}
	stream.in.mu.Lock()
	buffered := stream.in.buffered
	stream.in.mu.Unlock()
	if buffered != streamWindow {
		t.Fatalf("queued %d bytes, want the window %d", buffered, streamWindow)
	}
	for got := 0; got < streamWindow; {
		f, err := stream.in.pop(context.Background())
		if err != nil {
			t.Fatalf("queued frame lost: %v", err)
		}
		got += len(f.Data)
	}
	if _, err := stream.in.pop(context.Background()); !errors.Is(err, errWindowExceeded) {
		t.Fatalf("after the window: %v, want errWindowExceeded", err)
	}
	if _, err := stream.out.acquire(context.Background(), 1); !errors.Is(err, errStreamClosed) {
		t.Fatalf("writer of a failed stream: %v, want errStreamClosed", err)
	}
}

// A writer waits for credit, and resumes on a window update.
func TestSendWindowWaitsForCredit(t *testing.T) {
	w := newSendWindow()
	if n, err := w.acquire(context.Background(), streamWindow+1); err != nil || n != streamWindow {
		t.Fatalf("acquire = %d, %v; want the whole window", n, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := w.acquire(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("acquire without credit = %v, want it to wait", err)
	}
	got := make(chan int, 1)
	go func() {
		n, _ := w.acquire(context.Background(), streamFrameSize)
		got <- n
	}()
	stream := &tunnelStream{in: newHTTPFrameQueue(), out: w}
	stream.deliver(windowUpdate("s", 100))
	select {
	case n := <-got:
		if n != 100 {
			t.Fatalf("acquired %d after a 100-byte update", n)
		}
	case <-time.After(time.Second):
		t.Fatal("window update did not wake the writer")
	}
}

// gatedWriter is a client that does not read its response until released.
type gatedWriter struct {
	header  http.Header
	release chan struct{}
	mu      sync.Mutex
	body    bytes.Buffer
}

func (w *gatedWriter) Header() http.Header { return w.header }
func (w *gatedWriter) WriteHeader(int)     {}
func (w *gatedWriter) Write(p []byte) (int, error) {
	<-w.release
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.Write(p)
}

// countingReader counts how much of a request body the relay has read.
type countingReader struct {
	r    io.Reader
	read atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// settle waits until value stops changing and returns it.
func settle(value func() int64) int64 {
	last := value()
	for {
		time.Sleep(300 * time.Millisecond)
		now := value()
		if now == last {
			return now
		}
		last = now
	}
}

// TestTunnelSlowConsumerStallsOnlyItsStream (G7): over a real tunnel, a
// client that stops reading a large download, and a Member handler that
// stops reading a large upload, stall only their own stream: the sender
// stops within about one window, the receiving side never queues more than
// the window, and another stream and an RPC on the same connection still
// complete. Released, both transfers complete intact.
func TestTunnelSlowConsumerStallsOnlyItsStream(t *testing.T) {
	const size = 8 << 20
	const slack = 256 << 10 // pipe, bufio and copy buffers beside the window
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	var downloaded atomic.Int64
	uploadGate := make(chan struct{})
	uploaded := make(chan int, 1)
	projectMember := &fakeProjectClient{streamFn: func(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
		switch req.URL.Path {
		case "/projects/p/download":
			chunk := bytes.Repeat([]byte("d"), 16<<10)
			for sent := 0; sent < size; sent += len(chunk) {
				if _, err := w.Write(chunk); err != nil {
					return err
				}
				downloaded.Add(int64(len(chunk)))
			}
		case "/projects/p/upload":
			<-uploadGate
			n, _ := io.Copy(io.Discard, req.Body)
			uploaded <- int(n)
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = w.Write([]byte("ok"))
		}
		return nil
	}}
	deleted := make(chan struct{}, 1)
	member := &fakeMember{deleteProjectFn: func(context.Context, memberclient.AuthContext, project.ProjectRef) error {
		deleted <- struct{}{}
		return nil
	}}
	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, member, projectMember)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cli.Run(ctx) }()
	var remote Transport
	if !waitUntilTunnel(5*time.Second, func() bool {
		var ok bool
		remote, ok = srv.Client("member-1")
		return ok
	}) {
		t.Fatal("member never enrolled")
	}
	rc := remote.(*remoteMemberClient)
	auth := memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleAdmin}
	ref := project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "p"}
	homeQueued := func() int {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		most := 0
		for _, stream := range rc.streams {
			stream.in.mu.Lock()
			most = max(most, stream.in.buffered)
			stream.in.mu.Unlock()
		}
		return most
	}

	// Download to a client that does not read.
	client := &gatedWriter{header: make(http.Header), release: make(chan struct{})}
	downloadDone := make(chan error, 1)
	go func() {
		downloadDone <- remote.ServeProjectHTTP(ctx, auth, ref, client, httptest.NewRequest(http.MethodGet, "/projects/p/download", nil))
	}()
	waitUntilTunnel(5*time.Second, func() bool { return downloaded.Load() > 0 })
	stalled := settle(downloaded.Load)
	if stalled > streamWindow+slack {
		t.Fatalf("the Member wrote %d bytes to a client that reads nothing; want at most the window %d (+%d)", stalled, streamWindow, slack)
	}
	if queued := homeQueued(); queued > streamWindow {
		t.Fatalf("the Home queued %d bytes for one stream, over the window %d", queued, streamWindow)
	}

	// Upload to a Member handler that does not read.
	body := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("u"), size))}
	uploadDone := make(chan error, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/projects/p/upload", body)
		uploadDone <- remote.ServeProjectHTTP(ctx, auth, ref, httptest.NewRecorder(), req)
	}()
	waitUntilTunnel(5*time.Second, func() bool { return body.read.Load() > 0 })
	if sent := settle(body.read.Load); sent > streamWindow+slack {
		t.Fatalf("the Home sent %d bytes to a Member that reads nothing; want at most the window %d (+%d)", sent, streamWindow, slack)
	}

	// Other traffic on the same connection is not blocked.
	rec := httptest.NewRecorder()
	otherCtx, otherCancel := context.WithTimeout(ctx, 5*time.Second)
	defer otherCancel()
	if err := remote.ServeProjectHTTP(otherCtx, auth, ref, rec, httptest.NewRequest(http.MethodGet, "/projects/p/other", nil)); err != nil || rec.Body.String() != "ok" {
		t.Fatalf("another stream behind the stalled ones: err=%v body=%q", err, rec.Body.String())
	}
	if err := remote.DeleteProject(otherCtx, auth, ref); err != nil {
		t.Fatalf("an RPC behind the stalled streams: %v", err)
	}
	<-deleted

	// Released, both complete intact.
	close(client.release)
	close(uploadGate)
	if err := <-downloadDone; err != nil {
		t.Fatalf("download: %v", err)
	}
	if client.body.Len() != size || strings.Trim(client.body.String(), "d") != "" {
		t.Fatalf("download delivered %d bytes, want %d", client.body.Len(), size)
	}
	if err := <-uploadDone; err != nil {
		t.Fatalf("upload: %v", err)
	}
	if n := <-uploaded; n != size {
		t.Fatalf("upload delivered %d bytes, want %d", n, size)
	}
}

func TestCallRemovesPendingRequestOnContextCancellation(t *testing.T) {
	r := newRemoteMemberClient("member-1", "test-key", func(*agentpb.HomeMessage) error { return nil })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err := call[struct{}, struct{}](ctx, r, MethodDeleteProject, memberclient.AuthContext{}, project.ProjectRef{}, struct{}{})
	if err == nil {
		t.Fatal("call succeeded without a response")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) != 0 {
		t.Fatalf("pending requests = %d, want 0", len(r.pending))
	}
}

// TestTunnelOwnerAnswersBeforeReadingTheBody: an owner that answers without
// reading the request body (413 for an oversized body) ends its side, so
// the Home stops waiting for credit, discards the rest of the body and
// relays the answer instead of stalling.
func TestTunnelOwnerAnswersBeforeReadingTheBody(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})
	projectMember := &fakeProjectClient{streamFn: func(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil
	}}
	cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret"}, &fakeMember{}, projectMember)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cli.Run(ctx) }()
	var remote Transport
	if !waitUntilTunnel(5*time.Second, func() bool {
		var ok bool
		remote, ok = srv.Client("member-1")
		return ok
	}) {
		t.Fatal("member never enrolled")
	}
	reqCtx, reqCancel := context.WithTimeout(ctx, 10*time.Second)
	defer reqCancel()
	rec := httptest.NewRecorder()
	body := bytes.NewReader(bytes.Repeat([]byte("a"), 4*streamWindow))
	err := remote.ServeProjectHTTP(reqCtx, memberclient.AuthContext{Role: security.ProjectRoleAdmin}, project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "p"}, rec, httptest.NewRequest(http.MethodPost, "/projects/p/schedules", body))
	if err != nil || rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("err=%v status=%d, want 413", err, rec.Code)
	}
}
