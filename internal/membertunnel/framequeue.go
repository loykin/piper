package membertunnel

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/loykin/piper/internal/agentpb"
)

// Flow control of the project HTTP streams (docs/design/federation.md#stream-flow-control).
//
// Every stream on a tunnel connection shares one gRPC stream and one recv
// loop per side. The recv loop must never block on one stream, or a slow
// consumer would stall every other stream and RPC on the connection; and it
// must not queue without bound, or a slow consumer would grow memory
// without bound. Each direction of a stream therefore has a credit window
// of streamWindow bytes: the sender (sendWindow) sends data only against
// credit, and the receiver (httpFrameQueue) returns credit with a
// window_update frame once the stream's consumer has taken the data. The
// receiver's queue thus never holds more than streamWindow bytes of data; a
// frame beyond the window is a protocol violation and fails that stream
// only. A slow consumer stalls its own stream's sender and nothing else.
const (
	// streamWindow is the credit of one direction of one stream: the most
	// data its sender may have sent and its receiver not yet consumed.
	streamWindow = 1 << 20
	// streamFrameSize is the most data one frame carries.
	streamFrameSize = 32 << 10
)

var (
	errWindowExceeded = errors.New("membertunnel: stream frame exceeds the flow-control window")
	errStreamClosed   = errors.New("membertunnel: stream closed")
	// errPeerEnded: the peer has ended the stream and consumes nothing
	// more, so what is still written is discarded (streamConn.Write).
	errPeerEnded = errors.New("membertunnel: peer ended the stream")
)

// httpFrameQueue is the receive side of one stream direction: an
// order-preserving queue of frames between the connection's shared recv
// loop and the stream's own consumer goroutine. push never blocks and
// refuses data beyond streamWindow; pop blocks only the stream's consumer.
type httpFrameQueue struct {
	mu       sync.Mutex
	buf      []*agentpb.MemberHTTPStreamData
	buffered int // bytes of data in buf
	notify   chan struct{}
	closed   bool
	err      error
}

func newHTTPFrameQueue() *httpFrameQueue {
	return &httpFrameQueue{notify: make(chan struct{}, 1)}
}

// push queues frame. It fails with errWindowExceeded when the sender sent
// more data than the credit it was given; the caller then fails the stream.
func (q *httpFrameQueue) push(frame *agentpb.MemberHTTPStreamData) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	if q.buffered+len(frame.Data) > streamWindow {
		q.mu.Unlock()
		return errWindowExceeded
	}
	q.buf = append(q.buf, frame)
	q.buffered += len(frame.Data)
	q.mu.Unlock()
	q.wake()
	return nil
}

// close ends the queue: pop returns the frames already queued, then err.
// Only the first close sets err.
func (q *httpFrameQueue) close(err error) {
	q.mu.Lock()
	if !q.closed {
		q.closed, q.err = true, err
	}
	q.mu.Unlock()
	q.wake()
}

func (q *httpFrameQueue) wake() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// pop returns the next frame. It blocks until one is queued and returns the
// close error once the queue is closed and drained, or ctx's error.
func (q *httpFrameQueue) pop(ctx context.Context) (*agentpb.MemberHTTPStreamData, error) {
	for {
		q.mu.Lock()
		if len(q.buf) > 0 {
			frame := q.buf[0]
			q.buf[0] = nil
			q.buf = q.buf[1:]
			q.buffered -= len(frame.Data)
			q.mu.Unlock()
			return frame, nil
		}
		closed, err := q.closed, q.err
		q.mu.Unlock()
		if closed {
			if err == nil {
				err = errStreamClosed
			}
			return nil, err
		}
		select {
		case <-q.notify:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// sendWindow is the send side of one stream direction: the credit the peer
// has granted. Writers wait for credit, so a peer that stops consuming
// stalls only this stream's writers.
type sendWindow struct {
	mu      sync.Mutex
	credit  int
	closed  bool
	ended   bool          // the peer ended the stream
	changed chan struct{} // closed and replaced whenever credit or closed changes
}

func newSendWindow() *sendWindow {
	return &sendWindow{credit: streamWindow, changed: make(chan struct{})}
}

// acquire takes up to max bytes of credit, waiting until some is available,
// the window is closed or ended, or ctx is done.
func (w *sendWindow) acquire(ctx context.Context, max int) (int, error) {
	for {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return 0, errStreamClosed
		}
		if w.ended {
			w.mu.Unlock()
			return 0, errPeerEnded
		}
		if w.credit > 0 {
			n := min(w.credit, max)
			w.credit -= n
			w.mu.Unlock()
			return n, nil
		}
		changed := w.changed
		w.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// grant returns n bytes of credit from the peer.
func (w *sendWindow) grant(n int) {
	w.mu.Lock()
	w.credit += n
	w.signal()
	w.mu.Unlock()
}

// end records that the peer ended the stream: it will consume nothing more,
// so waiting writers stop waiting (errPeerEnded). An owner that answers
// before reading the whole request (413 on an oversized body) ends its
// side, and the rest of the body is discarded instead of stalling the
// sender for credit that never comes.
func (w *sendWindow) end() {
	w.mu.Lock()
	if !w.ended {
		w.ended = true
		w.signal()
	}
	w.mu.Unlock()
}

// close wakes every waiting writer with errStreamClosed.
func (w *sendWindow) close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		w.signal()
	}
	w.mu.Unlock()
}

func (w *sendWindow) signal() {
	close(w.changed)
	w.changed = make(chan struct{})
}

// tunnelStream is one project HTTP stream on a tunnel connection, as seen
// by one side: the frames from the peer and the credit to send to it.
type tunnelStream struct {
	in  *httpFrameQueue
	out *sendWindow
}

func newTunnelStream() *tunnelStream {
	return &tunnelStream{in: newHTTPFrameQueue(), out: newSendWindow()}
}

// deliver hands one frame from the connection's recv loop to the stream. It
// never blocks. A sender that overruns its window fails only this stream.
func (s *tunnelStream) deliver(frame *agentpb.MemberHTTPStreamData) {
	if frame.WindowUpdate > 0 {
		s.out.grant(int(frame.WindowUpdate))
		return
	}
	if err := s.in.push(frame); err != nil {
		s.close(err)
		return
	}
	if frame.End {
		s.out.end()
	}
}

// close fails the stream with err: its consumer sees err after the queued
// frames, and its writers stop waiting for credit.
func (s *tunnelStream) close(err error) {
	s.in.close(err)
	s.out.close()
}

// pumpFrames copies one stream's frames from the peer into inbound, in
// order, and returns credit to the peer (grant) after each data frame has
// been taken by the stream's consumer: a pipe write returns only once the
// reader has read all of it.
func pumpFrames(ctx context.Context, frames *httpFrameQueue, inbound *io.PipeWriter, grant func(n int)) {
	for {
		frame, err := frames.pop(ctx)
		if err != nil {
			_ = inbound.CloseWithError(err)
			return
		}
		if frame.Error != "" {
			_ = inbound.CloseWithError(errors.New(frame.Error))
			return
		}
		if len(frame.Data) > 0 {
			if _, err := inbound.Write(frame.Data); err != nil {
				return
			}
			grant(len(frame.Data))
		}
		if frame.End {
			_ = inbound.Close()
			return
		}
	}
}

// windowUpdate is the frame that returns n bytes of credit on stream id.
func windowUpdate(id string, n int) *agentpb.MemberHTTPStreamData {
	return &agentpb.MemberHTTPStreamData{StreamId: id, WindowUpdate: uint32(n)}
}
