package experimentchart

import (
	"errors"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	at := Layout{W: 6, H: 9}
	ok := []Chart{
		{ID: "1", Type: TypeBars, Y: "metric:fit/loss", Goal: GoalLowest, Layout: at},
		{ID: "2", Type: TypeCurve, Y: "metric:fit/val/loss", X: AxisTime, Layout: at},
		{ID: "3", Type: TypeScatter, Y: "metric:fit/loss", X: "param:fit/lr", Layout: Layout{X: 6, W: 6, H: 1}},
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
		"y must be":         with(func(c *Chart) { c.Y = "param:fit/lr" }),
		"x of a scatter":    with(func(c *Chart) { c.X = "fit/lr" }),
		"x of a curve":      with(func(c *Chart) { c.Type = TypeCurve }),
		"bars have no x":    with(func(c *Chart) { c.Type = TypeBars }),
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
