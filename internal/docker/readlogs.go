package docker

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	dockerclient "github.com/moby/moby/client"

	"github.com/loykin/piper/internal/workloadlog"
)

// ReadLogs reads a container's log as workloadlog.Read does. The cursor is the
// time up to which lines were read.
func ReadLogs(ctx context.Context, cli API, containerID, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	opts := dockerclient.ContainerLogsOptions{Follow: follow}
	after, _ := time.Parse(time.RFC3339Nano, cursor)
	if !after.IsZero() {
		opts.Since = cursor
	}
	return readLogs(ctx, cli, containerID, opts, after, emit)
}

// LastLine is the last line with text a container wrote, or "". It does not
// read the whole log, which can be large.
func LastLine(ctx context.Context, cli API, containerID string) string {
	return workloadlog.Last(func(emit func(workloadlog.Line) error) error {
		return readLogs(ctx, cli, containerID, dockerclient.ContainerLogsOptions{Tail: "100"}, time.Time{}, emit)
	})
}

func readLogs(ctx context.Context, cli API, containerID string, opts dockerclient.ContainerLogsOptions, after time.Time, emit func(workloadlog.Line) error) error {
	opts.ShowStdout, opts.ShowStderr, opts.Timestamps = true, true, true
	rc, err := cli.ContainerLogs(ctx, containerID, opts)
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("docker logs: %w", err)
	}
	defer func() { _ = rc.Close() }()

	var emitErr error
	latest := after // of both streams: a line of one can come after a later one of the other
	stream := func(name string) *streamLines {
		return &streamLines{stream: name, after: after, emit: func(l workloadlog.Line) error {
			if l.Ts.After(latest) {
				latest = l.Ts
			}
			l.Cursor = latest.Format(time.RFC3339Nano)
			emitErr = emit(l)
			return emitErr
		}}
	}
	stdout, stderr := stream(workloadlog.StreamStdout), stream(workloadlog.StreamStderr)
	_, err = stdcopy.StdCopy(stdout, stderr, rc)
	switch {
	case emitErr != nil:
		return emitErr
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		slog.Debug("docker logs: stream broke off", "container_id", containerID, "err", err)
		return nil
	}
	for _, s := range []*streamLines{stdout, stderr} {
		if len(s.text) > 0 { // the last line, printed without its end
			if err := s.send(); err != nil {
				return err
			}
		}
	}
	return nil
}

// streamLines gets the messages of one stream, one per Write, each with the
// time in front. A long line is several messages with the time of the first.
type streamLines struct {
	stream string
	after  time.Time
	emit   func(workloadlog.Line) error
	ts     time.Time
	text   []byte
}

func (s *streamLines) Write(p []byte) (int, error) {
	stamp, text, _ := bytes.Cut(p, []byte(" "))
	ts, err := time.Parse(time.RFC3339Nano, string(stamp))
	if err != nil || !ts.After(s.after) {
		return len(p), nil
	}
	s.ts = ts
	line, _, ended := bytes.Cut(text, []byte("\n"))
	s.text = append(s.text, line...)
	if ended {
		if err := s.send(); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (s *streamLines) send() error {
	text := strings.TrimSuffix(string(s.text), "\r")
	s.text = s.text[:0]
	return s.emit(workloadlog.Line{Ts: s.ts, Stream: s.stream, Text: text})
}
