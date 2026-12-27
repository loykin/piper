package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	dockerclient "github.com/moby/moby/client"

	"github.com/loykin/piper/internal/workloadlog"
	"github.com/loykin/piper/internal/workloadlog/logtest"
)

// keptLogClient answers like the daemon with timestamps on: a frame has at most
// 16 KB of a line, and each frame of a line has the line's time in front.
type keptLogClient struct {
	API
	log *logtest.KeptLog
}

func (c keptLogClient) ContainerLogs(ctx context.Context, _ string, opts dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	if !opts.Timestamps {
		return nil, errors.New("asked for no timestamps")
	}
	since, _ := time.Parse(time.RFC3339Nano, opts.Since)
	r, w := io.Pipe()
	context.AfterFunc(ctx, func() { _ = r.CloseWithError(ctx.Err()) })
	go func() {
		buf := bufio.NewWriterSize(w, 1<<20)
		c.log.Send(since, opts.Follow, func(rec logtest.Record) error {
			for text := rec.Text; text != ""; {
				part := text[:min(len(text), 16<<10)]
				text = text[len(part):]
				writeFrame(buf, stdcopy.Stdout, []byte(rec.Ts.Format(time.RFC3339Nano)+" "+part))
			}
			return buf.Flush()
		})
		_ = w.Close()
	}()
	return r, nil
}

func TestReadLogsContract(t *testing.T) {
	logtest.RunContract(t, func(*testing.T) logtest.Workload {
		log := logtest.NewKeptLog()
		return logtest.Workload{Print: log.Print, Break: log.Break, End: log.End,
			Read: func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
				return ReadLogs(ctx, keptLogClient{log: log}, "c", cursor, follow, emit)
			}}
	})
}

type logClient struct {
	API
	logs dockerclient.ContainerLogsResult
	err  error
}

func (c *logClient) ContainerLogs(context.Context, string, dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	return c.logs, c.err
}

func TestReadLogsSplitsTheStreams(t *testing.T) {
	r, w := io.Pipe()
	go func() {
		writeFrame(w, stdcopy.Stdout, []byte("2026-12-27T00:00:01Z out\n"))
		writeFrame(w, stdcopy.Stderr, []byte("2026-12-27T00:00:03Z err\n"))
		writeFrame(w, stdcopy.Stdout, []byte("2026-12-27T00:00:02Z late\n"))
		_ = w.Close()
	}()
	var got []workloadlog.Line
	if err := ReadLogs(t.Context(), &logClient{logs: r}, "c", "", false, func(l workloadlog.Line) error {
		got = append(got, l)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Stream != workloadlog.StreamStdout || got[1].Stream != workloadlog.StreamStderr || got[1].Ts.Second() != 3 {
		t.Fatalf("lines = %+v", got)
	}
	// Going on after the last line must not repeat the other stream's.
	if got[2].Ts.Second() != 2 || got[2].Cursor != got[1].Cursor {
		t.Fatalf("lines = %+v, want the cursor never to go back", got)
	}
}

func TestReadLogsOfAMissingContainerHasNoLines(t *testing.T) {
	cli := &logClient{err: cerrdefs.ErrNotFound}
	if err := ReadLogs(t.Context(), cli, "c", "", true, func(workloadlog.Line) error { return errors.New("a line") }); err != nil {
		t.Fatal(err)
	}
	cli.err = errors.New("daemon down")
	if err := ReadLogs(t.Context(), cli, "c", "", true, nil); err == nil {
		t.Fatal("a daemon that does not answer is not an empty log")
	}
}

func writeFrame(dst io.Writer, stream stdcopy.StdType, payload []byte) {
	header := make([]byte, 8)
	header[0] = byte(stream)
	binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))
	_, _ = dst.Write(append(header, payload...))
}
