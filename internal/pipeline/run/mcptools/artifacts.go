package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/pipeline/run"
)

// maxNotebookBytes is the largest .ipynb that is read as cells. Its images count.
const maxNotebookBytes = 32 << 20

type artifactArgs struct {
	RunID    string `json:"run_id"`
	Step     string `json:"step"`
	Path     string `json:"path"`
	Limit    int    `json:"limit"`
	Offset   int64  `json:"offset"`
	MaxBytes int    `json:"max_bytes"`
}

type artifactItem struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

func (q request) listArtifacts(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a := artifactArgs{Limit: maxLimit}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	switch {
	case a.RunID == "":
		return nil, invalid("run_id is required")
	case a.Limit < 1 || a.Limit > maxArtifacts:
		return nil, invalid("limit must be between 1 and %d", maxArtifacts)
	case a.Offset < 0:
		return nil, invalid("offset must not be negative")
	}
	if _, err := q.runWithFiles(ctx, a.RunID); err != nil {
		return nil, err
	}
	steps, err := q.Artifacts.List(ctx, q.projectID, a.RunID)
	if err != nil {
		return nil, internal("the artifacts", err)
	}
	items := []artifactItem{}
	for _, s := range steps {
		if a.Step != "" && s.Step != a.Step {
			continue
		}
		for _, artifact := range s.Artifacts {
			for _, f := range artifact.Files {
				items = append(items, artifactItem{Path: path.Join(s.Step, artifact.Name, f.Path), Size: f.Size, ModifiedAt: f.ModifiedAt})
			}
		}
	}
	slices.SortFunc(items, func(x, y artifactItem) int { return strings.Compare(x.Path, y.Path) })
	total := len(items)
	from := int(min(a.Offset, int64(total)))
	items = items[from:min(from+a.Limit, total)]
	return listed("file(s)", "files", items, len(items), total)
}

const maxArtifacts = 1000

type artifactText struct {
	RunID string `json:"run_id"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	// Format is text, notebook (its cells written out) or binary (no text).
	Format string `json:"format"`
	Text   string `json:"text,omitempty"`
	Offset int64  `json:"offset"`
	// NextOffset is the offset that goes on after this text, if any is left.
	NextOffset int64 `json:"next_offset,omitempty"`
}

// mayReadContents is the project's rule for what is in artifacts.
func (q request) mayReadContents(ctx context.Context) error {
	allowed, err := q.ArtifactContents(ctx, q.projectID)
	if err != nil {
		return internal("the project's policy", err)
	}
	if !allowed {
		return errors.New("a project admin turned off reading artifact contents; piper_list_run_artifacts still gives names and sizes")
	}
	return nil
}

func (q request) readArtifact(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a := artifactArgs{MaxBytes: maxAnswerBytes}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	step, rest, _ := strings.Cut(a.Path, "/")
	switch {
	case a.RunID == "" || step == "" || rest == "":
		return nil, invalid("run_id and path are required; piper_list_run_artifacts gives the paths")
	case a.MaxBytes < utf8.UTFMax || a.MaxBytes > maxAnswerBytes:
		return nil, invalid("max_bytes must be between %d and %d", utf8.UTFMax, maxAnswerBytes)
	case a.Offset < 0:
		return nil, invalid("offset must not be negative")
	}
	if _, err := q.runWithFiles(ctx, a.RunID); err != nil {
		return nil, err
	}
	if err := q.mayReadContents(ctx); err != nil {
		return nil, err
	}
	file, size, err := q.Artifacts.Open(ctx, q.projectID, a.RunID, step, rest)
	if errors.Is(err, run.ErrNotFound) {
		return nil, fmt.Errorf("run %q has no artifact file %q", a.RunID, a.Path)
	}
	if err != nil {
		return nil, internal("the artifact", err)
	}
	defer func() { _ = file.Close() }()

	out := artifactText{RunID: a.RunID, Path: a.Path, Size: size, Format: "text", Offset: a.Offset}
	content, length := io.Reader(file), size
	if strings.HasSuffix(a.Path, ".ipynb") && size <= maxNotebookBytes {
		data, err := io.ReadAll(io.LimitReader(file, maxNotebookBytes))
		if err != nil {
			return nil, internal("the artifact", err)
		}
		if nb, err := jupyter.ParseNotebook(data); err == nil {
			data, out.Format = []byte(notebookText(nb)), "notebook"
		}
		content, length = bytes.NewReader(data), int64(len(data))
	}
	if a.Offset > length {
		return nil, invalid("offset is past the end, %d", length)
	}
	if _, err := io.CopyN(io.Discard, content, a.Offset); err != nil {
		return nil, internal("the artifact", err)
	}
	chunk, err := io.ReadAll(io.LimitReader(content, int64(a.MaxBytes)))
	if err != nil {
		return nil, internal("the artifact", err)
	}
	more := a.Offset+int64(len(chunk)) < length
	text, ok := wholeRunes(chunk, a.Offset > 0, more)
	if !ok {
		out.Format, out.Offset = "binary", 0
		return piperMCP.TextResult(fmt.Sprintf("%s is not UTF-8 text (%d bytes), so it has no text to read", a.Path, size), out)
	}
	out.Text = string(text)
	summary := fmt.Sprintf("%s: %d bytes from %d of %d", a.Path, len(text), a.Offset, length)
	if next := a.Offset + int64(len(text)); more {
		out.NextOffset = next
		summary += fmt.Sprintf("; go on with offset %d", next)
	}
	return piperMCP.TextResult(summary, out)
}

// wholeRunes is chunk without the part of a character that the next chunk
// has, and false when it is not text. Only an offset the caller made up starts
// inside a character; its rest is replaced, so offsets keep counting bytes.
func wholeRunes(chunk []byte, inside, more bool) ([]byte, bool) {
	if inside {
		for i := 0; i < len(chunk) && i < utf8.UTFMax-1 && !utf8.RuneStart(chunk[i]); i++ {
			chunk[i] = '?'
		}
	}
	if more {
		for i := 1; i < utf8.UTFMax && i <= len(chunk); i++ {
			if tail := chunk[len(chunk)-i:]; utf8.RuneStart(tail[0]) {
				if !utf8.FullRune(tail) {
					chunk = chunk[:len(chunk)-i]
				}
				break
			}
		}
	}
	return chunk, utf8.Valid(chunk) && bytes.IndexByte(chunk, 0) < 0
}

// notebookText writes a notebook out as an agent reads it: the source and the
// text output of every cell. Of an image, or another output without text, only
// the type is given.
func notebookText(nb *jupyter.Notebook) string {
	var b strings.Builder
	section := func(title, text string) {
		lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
		for i, line := range lines {
			lines[i] = asLeft(line)
		}
		fmt.Fprintf(&b, "%s\n%s\n", title, strings.Join(lines, "\n"))
	}
	for i, cell := range nb.Cells {
		section(fmt.Sprintf("## cell %d (%s)", i, cell.CellType), cell.Source.String())
		for i := 0; i < len(cell.Outputs); i++ {
			o := cell.Outputs[i]
			switch o.OutputType {
			case "stream":
				// What was printed bit by bit is one text.
				text := o.Text.String()
				for i+1 < len(cell.Outputs) && cell.Outputs[i+1].OutputType == "stream" && cell.Outputs[i+1].Name == o.Name {
					i++
					text += cell.Outputs[i].Text.String()
				}
				section("--- "+o.Name, text)
			case "error":
				section("--- error: "+o.Ename+": "+o.Evalue, strings.Join(o.Traceback, "\n"))
			default:
				section("--- output", outputText(o.Data))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func outputText(data map[string]json.RawMessage) string {
	for _, mime := range []string{"text/markdown", "text/plain", "text/html"} {
		var text jupyter.Source
		if raw, ok := data[mime]; ok && json.Unmarshal(raw, &text) == nil {
			for other := range data {
				if strings.HasPrefix(other, "image/") {
					return text.String() + "\n[" + other + " not shown]"
				}
			}
			return text.String()
		}
	}
	types := make([]string, 0, len(data))
	for mime := range data {
		types = append(types, mime)
	}
	slices.Sort(types)
	return "[" + strings.Join(types, ", ") + " not shown]"
}
