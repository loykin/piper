package mcptools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/workloadlog"
)

const (
	defaultLogLines = 200
	maxLogLines     = 2000
	maxLogContext   = 20
	// maxAnswerBytes bounds the text of one answer, which an agent reads whole.
	maxAnswerBytes = 64 << 10
	maxLineBytes   = 4 << 10
)

type logArgs struct {
	RunID     string `json:"run_id"`
	Step      string `json:"step"`
	Attempt   int    `json:"attempt"`
	StartLine int    `json:"start_line"`
	MaxLines  int    `json:"max_lines"`
	Search    string `json:"search"`
	Context   int    `json:"context"`
}

type logLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

type stepLog struct {
	RunID      string     `json:"run_id"`
	Step       string     `json:"step"`
	Attempt    int        `json:"attempt"`
	Status     string     `json:"status"`
	Ended      bool       `json:"ended"`
	TotalLines int        `json:"total_lines"`
	LastLineAt *time.Time `json:"last_line_at,omitempty"`
	// Matches counts the lines that match search, those not answered included.
	Matches *int      `json:"matches,omitempty"`
	Lines   []logLine `json:"lines"`
	// NextLine is the start_line that goes on after these lines, if any are left.
	NextLine int `json:"next_line,omitempty"`
}

func (q request) readStepLog(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a := logArgs{MaxLines: defaultLogLines}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	switch {
	case a.RunID == "" || a.Step == "":
		return nil, invalid("run_id and step are required")
	case a.MaxLines < 1 || a.MaxLines > maxLogLines:
		return nil, invalid("max_lines must be between 1 and %d", maxLogLines)
	case a.Context < 0 || a.Context > maxLogContext:
		return nil, invalid("context must be between 0 and %d", maxLogContext)
	case a.Attempt < 0 || a.StartLine < 0:
		return nil, invalid("attempt and start_line must not be negative")
	}
	var search *regexp.Regexp
	if a.Search != "" {
		var err error
		if search, err = regexp.Compile("(?i)" + a.Search); err != nil {
			return nil, invalid("search: %v", err)
		}
	}
	r, err := q.runWithFiles(ctx, a.RunID)
	if err != nil {
		return nil, err
	}
	if q.Hooks != nil {
		if err := q.Hooks.BeforeGetLogs(ctx, q.http, a.RunID, a.Step); err != nil {
			return nil, err
		}
	}
	steps, err := q.Steps.List(ctx, q.projectID, a.RunID)
	if err != nil {
		return nil, internal("the steps", err)
	}
	out := stepLog{RunID: a.RunID, Step: a.Step, Attempt: a.Attempt}
	names := make([]string, 0, len(steps))
	for _, s := range steps {
		names = append(names, s.StepName)
		if s.StepName == a.Step {
			if a.Attempt > s.Attempts {
				return nil, fmt.Errorf("step %q has had %d attempt(s)", a.Step, s.Attempts)
			}
			if a.Attempt == 0 {
				out.Attempt = s.Attempts
			}
			names = nil
			break
		}
	}
	if names != nil {
		return nil, fmt.Errorf("run %q has no step %q; its steps: %s", a.RunID, a.Step, strings.Join(names, ", "))
	}
	state, err := run.AttemptLog(ctx, r, steps, a.Step, a.Attempt, q.StepLog)
	if err != nil {
		return nil, internal("the log", err)
	}
	out.Status, out.Ended = state.Status, state.Ended
	w := logWindow{args: a, search: search}
	if state.Read != nil {
		if err := state.Read(ctx, "", false, w.add); err != nil {
			return nil, internal("the log", err)
		}
	}
	out.TotalLines, out.Lines, out.NextLine = w.total, append([]logLine{}, w.lines...), w.next
	if !w.last.IsZero() {
		out.LastLineAt = &w.last
	}
	if search != nil {
		out.Matches = &w.matches
	}
	text := fmt.Sprintf("%d of %d line(s) of step %s, which is %s", len(out.Lines), out.TotalLines, a.Step, out.Status)
	if out.NextLine > 0 {
		text += fmt.Sprintf("; go on with start_line %d", out.NextLine)
	}
	return piperMCP.TextResult(text, out)
}

// logWindow keeps the part of a log an answer has while the whole of it goes
// by: the end, the lines from start_line, or the lines that match with those
// around them.
type logWindow struct {
	args    logArgs
	search  *regexp.Regexp
	lines   []logLine
	bytes   int
	total   int
	matches int
	next    int
	last    time.Time

	before []logLine // the context lines before the next match
	after  int       // context lines still to come after the last match
}

func (w *logWindow) add(l workloadlog.Line) error {
	w.total++
	if !l.Ts.IsZero() {
		w.last = l.Ts
	}
	line := logLine{Line: w.total, Text: shown(l.Text)}
	switch {
	case w.search != nil:
		w.match(line)
	case w.args.StartLine > 0:
		if line.Line >= w.args.StartLine && w.next == 0 {
			if w.full(line) {
				w.next = line.Line
			} else {
				w.keep(line)
			}
		}
	default:
		w.keep(line)
		for len(w.lines) > w.args.MaxLines || w.bytes > maxAnswerBytes {
			w.bytes -= len(w.lines[0].Text)
			w.lines = w.lines[1:]
		}
	}
	return nil
}

func (w *logWindow) match(line logLine) {
	matched := w.search.MatchString(line.Text)
	if matched {
		w.matches++
	}
	if line.Line < w.args.StartLine || w.next != 0 {
		return
	}
	switch {
	case matched:
		block := append(w.before, line)
		if w.full(block...) {
			w.next = line.Line
			return
		}
		w.keep(block...)
		w.before, w.after = nil, w.args.Context
	case w.after > 0 && !w.full(line):
		w.after--
		w.keep(line)
	case w.args.Context > 0:
		w.after = 0
		w.before = append(w.before, line)
		if len(w.before) > w.args.Context {
			w.before = w.before[1:]
		}
	}
}

// full says that lines no longer fit. An answer has at least one block, so that
// reading on always gets further.
func (w *logWindow) full(lines ...logLine) bool {
	size := 0
	for _, l := range lines {
		size += len(l.Text)
	}
	return len(w.lines) > 0 && (len(w.lines)+len(lines) > w.args.MaxLines || w.bytes+size > maxAnswerBytes)
}

func (w *logWindow) keep(lines ...logLine) {
	for _, l := range lines {
		w.bytes += len(l.Text)
	}
	w.lines = append(w.lines, lines...)
}

var terminalCodes = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// asLeft is a line as a terminal leaves it: without color codes, and of a
// progress bar that wrote over itself only the last state.
func asLeft(line string) string {
	line = terminalCodes.ReplaceAllString(strings.TrimRight(line, "\r"), "")
	return line[strings.LastIndexByte(line, '\r')+1:]
}

// shown is a log line as an answer has it. A very long one is cut.
func shown(text string) string {
	text = asLeft(text)
	if cut := len(text) - maxLineBytes; cut > 0 {
		text = fmt.Sprintf("%s… (%d more bytes)", text[:maxLineBytes], cut)
	}
	return strings.ToValidUTF8(text, "�")
}
