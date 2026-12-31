package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/pipeline/run"
)

const (
	defaultTableRows = 100
	maxTableRows     = 1000
)

type tableFilter struct {
	Column string `json:"column"`
	Values []any  `json:"values"`
}

type tableArgs struct {
	RunID   string        `json:"run_id"`
	Path    string        `json:"path"`
	Columns []string      `json:"columns"`
	Where   []tableFilter `json:"where"`
	Limit   int           `json:"limit"`
	Offset  int           `json:"offset"`
}

// readTable gives an agent the rows and columns it asks for of a table that a
// run kept, so it need not read the file whole. It counts and groups nothing.
func (q request) readTable(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a := tableArgs{Limit: defaultTableRows}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	switch {
	case a.RunID == "" || a.Path == "":
		return nil, invalid("run_id and path are required; piper_list_run_artifacts gives the paths")
	case a.Limit < 1 || a.Limit > maxTableRows:
		return nil, invalid("limit must be between 1 and %d", maxTableRows)
	case a.Offset < 0:
		return nil, invalid("offset must not be negative")
	}
	if _, err := q.runWithFiles(ctx, a.RunID); err != nil {
		return nil, err
	}
	if err := q.mayReadContents(ctx); err != nil {
		return nil, err
	}
	t, err := run.ReadTable(ctx, q.Artifacts, q.projectID, a.RunID, a.Path)
	switch {
	case errors.Is(err, run.ErrNoFile):
		return nil, fmt.Errorf("run %q has no artifact file %q", a.RunID, a.Path)
	case errors.Is(err, run.ErrTableTooLarge), errors.Is(err, run.ErrNotTable):
		return nil, fmt.Errorf("%w; piper_read_run_artifact reads the file as text", err)
	case err != nil:
		return nil, internal("the table", err)
	}
	column := func(name string) (int, error) {
		i := slices.IndexFunc(t.Columns, func(c run.TableColumn) bool { return c.Name == name })
		if i < 0 {
			names := make([]string, len(t.Columns))
			for i, c := range t.Columns {
				names[i] = c.Name
			}
			return 0, invalid("the table has no column %q; it has %q", name, names)
		}
		return i, nil
	}
	shown := make([]int, 0, len(t.Columns))
	for _, name := range a.Columns {
		i, err := column(name)
		if err != nil {
			return nil, err
		}
		shown = append(shown, i)
	}
	if len(a.Columns) == 0 {
		for i := range t.Columns {
			shown = append(shown, i)
		}
	}
	matching := t.Rows
	for _, f := range a.Where {
		i, err := column(f.Column)
		if err != nil {
			return nil, err
		}
		for _, v := range f.Values {
			switch v.(type) {
			case nil, string, float64:
			default:
				return nil, invalid("values of where are texts, numbers or null")
			}
		}
		kept := [][]any{}
		for _, row := range matching {
			if slices.Contains(f.Values, row[i]) {
				kept = append(kept, row)
			}
		}
		matching = kept
	}

	columns := make([]run.TableColumn, len(shown))
	for i, c := range shown {
		columns[i] = t.Columns[c]
	}
	rows, size, next := [][]any{}, 0, min(a.Offset, len(matching))
	for ; next < len(matching) && len(rows) < a.Limit; next++ {
		cells := make([]any, len(shown))
		for i, c := range shown {
			cells[i] = matching[next][c]
		}
		text, err := json.Marshal(cells)
		if err != nil {
			return nil, internal("the table", err)
		}
		if size += len(text); size > maxAnswerBytes {
			if len(rows) == 0 {
				return nil, errors.New("one row is longer than an answer may be; choose columns")
			}
			break
		}
		rows = append(rows, cells)
	}
	out := map[string]any{"columns": columns, "rows": rows, "matching_rows": len(matching), "table_rows": len(t.Rows), "offset": a.Offset}
	summary := fmt.Sprintf("%d of %d matching row(s)", len(rows), len(matching))
	if next < len(matching) {
		out["next_offset"] = next
		summary += fmt.Sprintf("; go on with offset %d", next)
	}
	return piperMCP.TextResult(summary, out)
}
