// Package workloadlog has what the log of a workload is to its readers: one
// per runtime (internal/processlog, internal/docker, internal/manifest/k8s),
// each on the log the runtime itself keeps.
package workloadlog

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/loykin/piper/internal/redact"
)

// Log streams, the values a line's Stream takes: stdout or stderr, or combined
// when the source (a pod's log, a process's file) interleaves both.
const (
	StreamStdout   = "stdout"
	StreamStderr   = "stderr"
	StreamCombined = "combined"
)

// Line is one line of a log. Cursor is the reader's own mark for going on after
// this line. Ts is zero where the source has no time for a line.
type Line struct {
	Cursor string
	Ts     time.Time
	Stream string
	Text   string
}

// Read calls emit for every line after cursor; "" and a cursor of another
// workload mean the first line there is. It returns at the end of the log, with
// follow once the workload has ended, or with emit's or ctx's error. A stream
// that breaks off has ended too: whoever still wants lines reads again from the
// last cursor. A workload that does not exist has no lines.
type Read func(ctx context.Context, cursor string, follow bool, emit func(Line) error) error

// Masked hides secret values in every line before emit gets it. The values are
// asked for once, when there is a line; without them no line is shown.
func Masked(emit func(Line) error, values func() ([]string, error)) func(Line) error {
	values = sync.OnceValues(values)
	return func(l Line) error {
		secrets, err := values()
		if err != nil {
			return err
		}
		l.Text = redact.Values(l.Text, secrets)
		return emit(l)
	}
}

// Last is the last line with text that read emits, trimmed, or "".
func Last(read func(emit func(Line) error) error) string {
	last := ""
	_ = read(func(l Line) error {
		if text := strings.TrimSpace(l.Text); text != "" {
			last = text
		}
		return nil
	})
	return last
}
