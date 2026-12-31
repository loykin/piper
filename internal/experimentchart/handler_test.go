package experimentchart

import (
	"errors"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/pipeline"
)

func TestCheck(t *testing.T) {
	at := Layout{W: 6, H: 9}
	ok := []Chart{
		{ID: "1", Type: TypeBars, Y: []string{"metric:fit/loss"}, Goal: pipeline.GoalLowest, Layout: at},
		{ID: "2", Type: TypeCurve, Y: []string{"metric:fit/val/loss"}, X: AxisTime, Layout: at},
		{ID: "3", Type: TypeScatter, Y: []string{"metric:fit/loss"}, X: "param:fit/lr", Layout: Layout{X: 6, W: 6, H: 1}},
		{ID: "4", Type: TypeStacked, Y: []string{"metric:fit/a", "metric:fit/b"}, Layout: at},
		{ID: "5", Type: TypeGrouped, Y: []string{"metric:fit/b"}, Layout: at},
	}
	if err := check("a / b", ok); err != nil {
		t.Fatal(err)
	}
	if err := check("e", nil); err != nil {
		t.Errorf("no charts = %v", err)
	}
	with := func(change func(*Chart)) []Chart {
		c := ok[2]
		change(&c)
		return []Chart{c}
	}
	for want, charts := range map[string][]Chart{
		"used twice":        {ok[0], ok[0]},
		"id is missing":     with(func(c *Chart) { c.ID = "" }),
		"type must be":      with(func(c *Chart) { c.Type = "pie" }),
		"y must be":         with(func(c *Chart) { c.Y = []string{"param:fit/lr"} }),
		"x of a scatter":    with(func(c *Chart) { c.X = "fit/lr" }),
		"x of a curve":      with(func(c *Chart) { c.Type = TypeCurve }),
		"bars has no x":     with(func(c *Chart) { c.Type = TypeBars }),
		"must be one":       with(func(c *Chart) { c.Y = append(c.Y, "metric:fit/a") }),
		"1 to 10 metrics":   with(func(c *Chart) { c.Type, c.X, c.Y = TypeStacked, "", nil }),
		"twice":             with(func(c *Chart) { c.Type, c.X, c.Y = TypeGrouped, "", []string{"metric:a/b", "metric:a/b"} }),
		"only bars have":    with(func(c *Chart) { c.Goal = pipeline.GoalLowest }),
		"goal must be":      with(func(c *Chart) { c.Goal = "best" }),
		"title is too long": with(func(c *Chart) { c.Title = strings.Repeat("t", 301) }),
		"inside 12 columns": with(func(c *Chart) { c.Layout.X = 7 }),
		"more than 60":      make([]Chart, 61),
	} {
		if err := check("e", charts); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v; want %q", err, want)
		}
	}
	if err := check(" ", ok); !errors.Is(err, ErrInvalid) {
		t.Errorf("no experiment = %v", err)
	}
}
