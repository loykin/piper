// Package experimentchart owns what people put on the page of an experiment: a
// description and the charts they arrange. It knows no metric values: a chart
// names what to draw, and the page draws it.
package experimentchart

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/loykin/piper/internal/pipeline"
)

// What a chart draws.
const (
	TypeBars    = "bars"    // the last value of metric Y, a bar per run
	TypeCurve   = "curve"   // every value of metric Y, a line per run
	TypeScatter = "scatter" // metric Y over a metric or parameter X, a point per run
	TypeStacked = "stacked" // the last values of metrics Y on top of each other, a bar per run
	TypeGrouped = "grouped" // the last values of metrics Y side by side, a group per run
	TypePie     = "pie"     // the last values of metrics Y as parts of a whole, a pie per run

	// Of a file too, stacked, grouped and pie draw its columns Y over its column X.
	TypeLine      = "line"      // columns Y of a file over its column X, a time or a number
	TypeHistogram = "histogram" // how the numbers in column Y of a file spread
	TypeTable     = "table"     // columns Y of a file as they are, or all
	TypeOutput    = "output"    // a picture, a text or tagged notebook cells as they are
)

var types = []string{TypeBars, TypeCurve, TypeScatter, TypeStacked, TypeGrouped, TypePie, TypeLine, TypeHistogram, TypeTable, TypeOutput}

// The horizontal axis of a curve.
const (
	AxisRecord = "record" // the order of the values
	AxisTime   = "time"   // the time since the run's first value
)

// Columns is the width of the grid charts are placed on.
const Columns = 12

const (
	maxCharts  = 60
	maxMetrics = 10
	maxColumns = 50
	maxText    = 300
	maxRow     = 10_000
	maxHeight  = 60

	maxDescription = 5000
)

var (
	// ErrInvalid is wrapped with what is wrong with a page.
	ErrInvalid = errors.New("invalid page")
	// ErrChanged refuses to write over a page the caller has not seen.
	ErrChanged = errors.New("somebody else changed the page of this experiment")
)

// Page is what people put on an experiment's page. It is stored, answered and
// exported in this one form, so a new part of the page is a field here.
type Page struct {
	Description string `json:"description,omitempty"`
	// Charts is nil while nobody arranged them: the page shows its default ones.
	Charts []Chart `json:"charts,omitzero"`
}

// Chart is one chart and its place on the grid.
type Chart struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
	// File is the file to draw of every run, as step/artifact/path, and empty for
	// a chart of metrics. An output shows it; the others read a CSV or TSV.
	File string `json:"file,omitempty"`
	// Y is the metrics it draws, as metric:step/key: several in the order given
	// for stacked, grouped and pie, one for the others. Of a file it is the
	// columns, as column:name.
	Y []string `json:"y"`
	// X is metric:step/key or param:step/key of a scatter, the axis of a curve,
	// column:name of a file that is no histogram and no table, and empty for the
	// others.
	X string `json:"x,omitempty"`
	// Series is the column of a file whose values are drawn apart.
	Series string `json:"series,omitempty"`
	// Goal is of bars, and empty when what the pipeline declares of the metric
	// goes, or else the page's guess from its name.
	Goal string `json:"goal,omitempty"`
	// Colors is #rrggbb of some of what has a name in a stacked, grouped, pie or
	// line: the metric or column as in Y, the value of Series, or the slice.
	Colors map[string]string `json:"colors,omitempty"`
	Layout Layout            `json:"layout"`
}

// Layout is a place on the grid, in columns and rows.
type Layout struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// isField says whether s is kind:step/key.
func isField(s, kind string) bool {
	rest, ok := strings.CutPrefix(s, kind+":")
	step, key, found := strings.Cut(rest, "/")
	return ok && found && step != "" && key != "" && len(s) <= maxText
}

// isColumn says whether s is column:name.
func isColumn(s string) bool {
	name, ok := strings.CutPrefix(s, "column:")
	return ok && name != "" && len(s) <= maxText
}

// The files each kind of chart takes, by the end of their names. The page shows
// others only one at a time.
var (
	tableFiles  = []string{".csv", ".tsv"}
	outputFiles = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".md", ".ipynb"}
)

// isFile says whether s is step/artifact/path of a file with one of the endings.
func isFile(s string, endings []string) bool {
	parts := strings.Split(s, "/")
	if len(parts) < 3 || len(s) > maxText || slices.Contains(parts, "") || slices.Contains(parts, "..") || slices.Contains(parts, ".") {
		return false
	}
	return slices.Contains(endings, strings.ToLower(path.Ext(s)))
}

func (c Chart) checkMetrics() error {
	if c.Series != "" {
		return errors.New("only a chart of a file has a series")
	}
	several := false
	switch c.Type {
	case TypeStacked, TypeGrouped, TypePie:
		several = true
		if c.X != "" {
			return fmt.Errorf("%s of metrics has no x", c.Type)
		}
	case TypeBars:
		if c.X != "" {
			return fmt.Errorf("%s has no x", c.Type)
		}
	case TypeCurve:
		if c.X != AxisRecord && c.X != AxisTime {
			return fmt.Errorf("x of a curve must be %s or %s", AxisRecord, AxisTime)
		}
	case TypeScatter:
		if !isField(c.X, "metric") && !isField(c.X, "param") {
			return errors.New("x of a scatter must be metric:<step>/<key> or param:<step>/<key>")
		}
	}
	switch {
	case !several && len(c.Y) != 1:
		return fmt.Errorf("y of %s must be one metric", c.Type)
	case len(c.Y) == 0 || len(c.Y) > maxMetrics:
		return fmt.Errorf("y must be 1 to %d metrics", maxMetrics)
	}
	for _, y := range c.Y {
		if !isField(y, "metric") {
			return errors.New("y must be metric:<step>/<key>")
		}
	}
	return nil
}

func (c Chart) checkFile() error {
	endings := tableFiles
	if c.Type == TypeOutput {
		endings = outputFiles
	}
	if !isFile(c.File, endings) {
		return fmt.Errorf("file of %s must be <step>/<artifact>/<path> of a %s", c.Type, strings.Join(endings, ", "))
	}
	least, most, hasX := 1, maxMetrics, true
	switch c.Type {
	case TypeStacked, TypeGrouped, TypeLine:
	case TypePie:
		most = 1
	case TypeHistogram:
		most, hasX = 1, false
	case TypeTable:
		least, most, hasX = 0, maxColumns, false
	case TypeOutput:
		least, most, hasX = 0, 0, false
	default:
		return fmt.Errorf("%s draws metrics, not a file", c.Type)
	}
	if len(c.Y) < least || len(c.Y) > most {
		return fmt.Errorf("y of %s must be %d to %d columns", c.Type, least, most)
	}
	for _, y := range c.Y {
		if !isColumn(y) {
			return errors.New("y of a file must be column:<name>")
		}
	}
	switch {
	case hasX && !isColumn(c.X):
		return fmt.Errorf("x of %s must be column:<name>", c.Type)
	case !hasX && c.X != "":
		return fmt.Errorf("%s has no x", c.Type)
	case c.Series == "":
		return nil
	case !isColumn(c.Series):
		return errors.New("series must be column:<name>")
	case !hasX || c.Type == TypePie || len(c.Y) != 1:
		return errors.New("only stacked, grouped and line with one y have a series")
	}
	return nil
}

var color = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (c Chart) checkColors() error {
	if len(c.Colors) > 0 && !slices.Contains([]string{TypeStacked, TypeGrouped, TypePie, TypeLine}, c.Type) {
		return fmt.Errorf("%s has no colors to choose", c.Type)
	}
	if len(c.Colors) > maxColumns {
		return fmt.Errorf("more than %d colors", maxColumns)
	}
	for name, value := range c.Colors {
		if len(name) > maxText || !color.MatchString(value) {
			return fmt.Errorf("color of %.50q must be #rrggbb", name)
		}
	}
	return nil
}

func (c Chart) check() error {
	switch {
	case c.ID == "" || len(c.ID) > maxText:
		return errors.New("id is missing or too long")
	case len(c.Title) > maxText:
		return errors.New("title is too long")
	case c.Goal != "" && c.Goal != pipeline.GoalLowest && c.Goal != pipeline.GoalHighest:
		return fmt.Errorf("goal must be %s or %s", pipeline.GoalLowest, pipeline.GoalHighest)
	case c.Goal != "" && c.Type != TypeBars:
		return fmt.Errorf("only %s have a goal", TypeBars)
	case !slices.Contains(types, c.Type):
		return fmt.Errorf("type must be one of %s", strings.Join(types, ", "))
	}
	if err := c.checkColors(); err != nil {
		return err
	}
	for i, y := range c.Y {
		if slices.Contains(c.Y[:i], y) {
			return fmt.Errorf("y has %s twice", y)
		}
	}
	var err error
	switch {
	case c.File != "":
		err = c.checkFile()
	case c.Type == TypeLine || c.Type == TypeHistogram || c.Type == TypeTable || c.Type == TypeOutput:
		err = fmt.Errorf("%s needs a file", c.Type)
	default:
		err = c.checkMetrics()
	}
	if err != nil {
		return err
	}
	if l := c.Layout; l.X < 0 || l.Y < 0 || l.W < 1 || l.H < 1 || l.X+l.W > Columns || l.Y > maxRow || l.H > maxHeight {
		return fmt.Errorf("layout must be inside %d columns", Columns)
	}
	return nil
}

func check(experiment string, page Page) error {
	charts := page.Charts
	if strings.TrimSpace(experiment) == "" {
		return fmt.Errorf("%w: experiment is required", ErrInvalid)
	}
	if utf8.RuneCountInString(page.Description) > maxDescription {
		return fmt.Errorf("%w: description is longer than %d characters", ErrInvalid, maxDescription)
	}
	if len(charts) > maxCharts {
		return fmt.Errorf("%w: more than %d charts", ErrInvalid, maxCharts)
	}
	seen := map[string]bool{}
	for i, c := range charts {
		err := c.check()
		if err == nil && seen[c.ID] {
			err = errors.New("id is used twice")
		}
		if err != nil {
			return fmt.Errorf("%w: chart %d: %w", ErrInvalid, i+1, err)
		}
		seen[c.ID] = true
	}
	return nil
}

// Board is one row of experiment_charts.
type Board struct {
	ProjectID  string    `db:"project_id"`
	Experiment string    `db:"experiment"`
	PageJSON   string    `db:"page_json"`
	Revision   string    `db:"revision"`
	UpdatedBy  string    `db:"updated_by"`
	UpdatedAt  time.Time `db:"updated_at"`
}

// Repository persists boards.
type Repository interface {
	// Get returns nil for none.
	Get(ctx context.Context, projectID, experiment string) (*Board, error)
	// Save writes b if the stored revision is still from, which is empty when
	// there was none, and says whether it did.
	Save(ctx context.Context, from string, b *Board) (bool, error)
}
