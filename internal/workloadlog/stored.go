package workloadlog

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"time"
)

// Format is a line as a step's log file has it: "<RFC3339Nano time> <stream>
// <text>".
func Format(l Line) string {
	return l.Ts.UTC().Format(time.RFC3339Nano) + " " + l.Stream + " " + l.Text
}

// Parse is the inverse of Format.
func Parse(raw string) Line {
	ts, rest, _ := strings.Cut(raw, " ")
	stream, text, _ := strings.Cut(rest, " ")
	at, _ := time.Parse(time.RFC3339Nano, ts)
	return Line{Ts: at, Stream: stream, Text: text}
}

// ReadStored emits the lines of a step's stored log file. It is read as a whole
// or not at all, so its lines share one cursor.
func ReadStored(file io.Reader, emit func(Line) error) error {
	r := bufio.NewReader(file)
	for {
		raw, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if raw != "" {
			l := Parse(strings.TrimSuffix(raw, "\n"))
			l.Cursor = "stored"
			if err := emit(l); err != nil {
				return err
			}
		}
		if err != nil {
			return nil
		}
	}
}
