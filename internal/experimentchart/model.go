// Package experimentchart owns the charts people arrange on the page of an
// experiment. It knows no metric values: a chart names what to draw, and the
// page draws it.
package experimentchart

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/loykin/piper/internal/pipeline"
)

// What a chart draws.
const (
	TypeBars    = "bars"    // the last value of metric Y, a bar per run
	TypeCurve   = "curve"   // every value of metric Y, a line per run
	TypeScatter = "scatter" // metric Y over a metric or parameter X, a point per run
	TypeStacked = "stacked" // the last values of metrics Y on top of each other, a bar per run
	TypeGrouped = "grouped" // the last values of metrics Y side by side, a group per run
)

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
	maxText    = 300
	maxRow     = 10_000
	maxHeight  = 60
)

var (
	// ErrInvalid is wrapped with what is wrong with a chart.
	ErrInvalid = errors.New("invalid charts")
	// ErrChanged refuses to write over charts the caller has not seen.
	ErrChanged = errors.New("somebody else changed the charts of this experiment")
)

// Chart is one chart and its place on the grid.
type Chart struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
	// Y is the metrics it draws, as metric:step/key: several in the order given
	// for stacked and grouped, one for the others.
	Y []string `json:"y"`
	// X is metric:step/key or param:step/key of a scatter, the axis of a curve,
	// and empty for the others.
	X string `json:"x,omitempty"`
	// Goal is of bars, and empty when what the pipeline declares of the metric
	// goes, or else the page's guess from its name.
	Goal   string `json:"goal,omitempty"`
	Layout Layout `json:"layout"`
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

func (c Chart) checkY() error {
	several := c.Type == TypeStacked || c.Type == TypeGrouped
	switch {
	case !several && len(c.Y) != 1:
		return fmt.Errorf("y of %s must be one metric", c.Type)
	case len(c.Y) == 0 || len(c.Y) > maxMetrics:
		return fmt.Errorf("y must be 1 to %d metrics", maxMetrics)
	}
	for i, y := range c.Y {
		if !isField(y, "metric") {
			return errors.New("y must be metric:<step>/<key>")
		}
		if slices.Contains(c.Y[:i], y) {
			return fmt.Errorf("y has %s twice", y)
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
	}
	switch c.Type {
	case TypeBars, TypeStacked, TypeGrouped:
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
	default:
		return fmt.Errorf("type must be %s, %s, %s, %s or %s", TypeBars, TypeCurve, TypeScatter, TypeStacked, TypeGrouped)
	}
	if err := c.checkY(); err != nil {
		return err
	}
	if l := c.Layout; l.X < 0 || l.Y < 0 || l.W < 1 || l.H < 1 || l.X+l.W > Columns || l.Y > maxRow || l.H > maxHeight {
		return fmt.Errorf("layout must be inside %d columns", Columns)
	}
	return nil
}

func check(experiment string, charts []Chart) error {
	if strings.TrimSpace(experiment) == "" {
		return fmt.Errorf("%w: experiment is required", ErrInvalid)
	}
	if len(charts) > maxCharts {
		return fmt.Errorf("%w: more than %d", ErrInvalid, maxCharts)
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
	ChartsJSON string    `db:"charts_json"`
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
	// Delete says whether there was one.
	Delete(ctx context.Context, projectID, experiment string) (bool, error)
}
