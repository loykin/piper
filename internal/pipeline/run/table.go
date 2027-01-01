package run

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// What a table a step wrote may have: more is refused, not cut off, because a
// chart of a part of the rows says something else.
const (
	MaxTableBytes   = 5 << 20
	MaxTableRows    = 50_000
	MaxTableColumns = 100
)

// What the cells of a column are.
const (
	ColumnNumber = "number"
	ColumnTime   = "time" // a date, or a date and time
	ColumnText   = "text"
)

var (
	// ErrTableTooLarge is wrapped with the limit.
	ErrTableTooLarge = errors.New("the table is too large")
	// ErrNotTable is wrapped with what is wrong with the file.
	ErrNotTable = errors.New("not a table")
	// ErrNoFile is a file the run did not keep.
	ErrNoFile = errors.New("the run has no such file")
)

// Table is a CSV or TSV file a step kept, with what its columns are.
type Table struct {
	Path    string        `json:"path"`
	Columns []TableColumn `json:"columns"`
	// Rows have a cell per column: a number in a number column, else the text
	// as written, and null for none.
	Rows [][]any `json:"rows"`
}

// TableColumn is one column of a table.
type TableColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// ReadTable reads the CSV or TSV file at step/artifact/file of a run. The
// caller has checked that the run is the project's.
func ReadTable(ctx context.Context, artifacts ArtifactProvider, projectID, runID, file string) (*Table, error) {
	separator := ','
	switch strings.ToLower(path.Ext(file)) {
	case ".csv":
	case ".tsv":
		separator = '\t'
	default:
		return nil, fmt.Errorf("%w: the name ends neither in .csv nor in .tsv", ErrNotTable)
	}
	step, rest, _ := strings.Cut(file, "/")
	content, size, err := artifacts.Open(ctx, projectID, runID, step, rest)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNoFile
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = content.Close() }()
	if size > MaxTableBytes {
		return nil, fmt.Errorf("%w: %d bytes, and at most %d are read", ErrTableTooLarge, size, MaxTableBytes)
	}
	t, err := parseTable(content, separator)
	if err != nil {
		return nil, err
	}
	t.Path = file
	return t, nil
}

func parseTable(content io.Reader, separator rune) (*Table, error) {
	// Before the reader, which refuses a quote after the mark.
	text := bufio.NewReader(content)
	if mark, _ := text.Peek(3); string(mark) == "\ufeff" {
		_, _ = text.Discard(3)
	}
	r := csv.NewReader(text)
	r.Comma = separator
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: it is empty", ErrNotTable)
	}
	if err != nil {
		return nil, tableError(err)
	}
	if len(header) > MaxTableColumns {
		return nil, fmt.Errorf("%w: %d columns, and at most %d are read", ErrTableTooLarge, len(header), MaxTableColumns)
	}
	t := &Table{Rows: [][]any{}}
	seen := map[string]bool{}
	for i, name := range header {
		if !utf8.ValidString(name) {
			return nil, fmt.Errorf("%w: it is not UTF-8 text", ErrNotTable)
		}
		name = strings.Join(strings.Fields(name), " ")
		if name == "" { // the row numbers pandas writes
			name = fmt.Sprintf("column %d", i+1)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: two columns are called %q", ErrNotTable, name)
		}
		seen[name] = true
		t.Columns = append(t.Columns, TableColumn{Name: name})
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, tableError(err)
		}
		if len(rows) == MaxTableRows {
			return nil, fmt.Errorf("%w: at most %d rows are read", ErrTableTooLarge, MaxTableRows)
		}
		for _, cell := range row {
			if !utf8.ValidString(cell) {
				return nil, fmt.Errorf("%w: it is not UTF-8 text", ErrNotTable)
			}
		}
		rows = append(rows, row)
	}
	for i := range t.Columns {
		t.Columns[i].Type = columnType(rows, i)
	}
	for _, row := range rows {
		cells := make([]any, len(row))
		for i, cell := range row {
			switch {
			case strings.TrimSpace(cell) == "":
			case t.Columns[i].Type == ColumnNumber:
				if n, ok := tableNumber(cell); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
					cells[i] = n
				}
			default:
				cells[i] = cell
			}
		}
		t.Rows = append(t.Rows, cells)
	}
	return t, nil
}

func tableError(err error) error {
	var parse *csv.ParseError
	if errors.As(err, &parse) {
		return fmt.Errorf("%w: line %d: %w", ErrNotTable, parse.Line, parse.Err)
	}
	return err
}

// columnType is the type every cell with something in it has.
func columnType(rows [][]string, column int) string {
	number, date, zone, some := true, true, "", false
	for _, row := range rows {
		cell := strings.TrimSpace(row[column])
		if cell == "" {
			continue
		}
		if number {
			_, number = tableNumber(cell)
		}
		if date {
			z, ok := timeZone(cell)
			// Of several zones the clock times have no order.
			date = ok && (!some || z == zone)
			zone = z
		}
		some = true
	}
	switch {
	case !some:
		return ColumnText
	case number:
		return ColumnNumber
	case date:
		return ColumnTime
	default:
		return ColumnText
	}
}

// tableNumber refuses what only looks like a number: 007, and an id that has
// more digits than a number keeps.
func tableNumber(cell string) (float64, bool) {
	cell = strings.TrimSpace(cell)
	digits := strings.TrimLeft(cell, "+-")
	if len(digits) > 1 && digits[0] == '0' && digits[1] >= '0' && digits[1] <= '9' || strings.ContainsAny(cell, "xX_") {
		return 0, false
	}
	n, err := strconv.ParseFloat(cell, 64)
	if err != nil {
		return 0, false
	}
	const exact = 1 << 53
	if math.Abs(n) > exact && !strings.ContainsAny(cell, ".eEnN") {
		return 0, false
	}
	return n, true
}

// timeZone is the zone a date or time is written with, if cell is one.
func timeZone(cell string) (string, bool) {
	for _, layout := range []string{"2006-01-02", "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if _, err := time.Parse(layout, cell); err == nil {
			return "", true
		}
		if len(layout) > len("2006-01-02") {
			if t, err := time.Parse(layout+"Z07:00", cell); err == nil {
				return t.Format("Z07:00"), true
			}
		}
	}
	return "", false
}
