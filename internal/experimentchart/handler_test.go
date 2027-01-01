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
		{ID: "6", Type: TypePie, Y: []string{"metric:fit/a", "metric:fit/b"}, Layout: at},
		{ID: "7", Type: TypeStacked, File: "fit/out/by class.csv", X: "column:class", Y: []string{"column:count"}, Series: "column:kind", Colors: map[string]string{"ok": "#00aa0F"}, Layout: at},
		{ID: "8", Type: TypeLine, File: "fit/out/d/e.TSV", X: "column:day", Y: []string{"column:a", "column:b"}, Layout: at},
		{ID: "9", Type: TypeHistogram, File: "fit/out/e.csv", Y: []string{"column:error"}, Layout: at},
		{ID: "10", Type: TypeTable, File: "fit/out/e.csv", Layout: at},
		{ID: "12", Type: TypeOutput, File: "fit/out/d/roc curve.PNG", Layout: at},
		{ID: "11", Type: TypePie, File: "fit/out/e.csv", X: "column:class", Y: []string{"column:count"}, Layout: at},
	}
	if err := check("a / b", Page{Charts: ok}); err != nil {
		t.Fatal(err)
	}
	if err := check("e", Page{Description: strings.Repeat("한", 5000)}); err != nil {
		t.Errorf("only a description = %v", err)
	}
	with := func(change func(*Chart)) []Chart {
		c := ok[2]
		change(&c)
		return []Chart{c}
	}
	for want, charts := range map[string][]Chart{
		"used twice":             {ok[0], ok[0]},
		"id is missing":          with(func(c *Chart) { c.ID = "" }),
		"type must be":           with(func(c *Chart) { c.Type = "heatmap" }),
		"y must be":              with(func(c *Chart) { c.Y = []string{"param:fit/lr"} }),
		"x of a scatter":         with(func(c *Chart) { c.X = "fit/lr" }),
		"x of a curve":           with(func(c *Chart) { c.Type = TypeCurve }),
		"bars has no x":          with(func(c *Chart) { c.Type = TypeBars }),
		"must be one":            with(func(c *Chart) { c.Y = append(c.Y, "metric:fit/a") }),
		"1 to 10 metrics":        with(func(c *Chart) { c.Type, c.X, c.Y = TypeStacked, "", nil }),
		"twice":                  with(func(c *Chart) { c.Type, c.X, c.Y = TypeGrouped, "", []string{"metric:a/b", "metric:a/b"} }),
		"needs a file":           with(func(c *Chart) { c.Type, c.X = TypeHistogram, "" }),
		"only a chart of a file": with(func(c *Chart) { c.Series = "column:a" }),
		"not a file":             with(func(c *Chart) { c.File = "fit/out/a.csv" }),
		"of a .csv":              with(func(c *Chart) { c.Type, c.File = TypeTable, "fit/../a.csv" }),
		"of a .png":              with(func(c *Chart) { c.Type, c.File = TypeOutput, "fit/out/a.csv" }),
		"0 to 0 columns":         with(func(c *Chart) { c.Type, c.File = TypeOutput, "fit/out/a.png" }),
		"must be column:":        with(func(c *Chart) { c.Type, c.File = TypeLine, "fit/out/a.csv" }),
		"0 to 50": with(func(c *Chart) {
			c.Type, c.File, c.X, c.Y = TypeTable, "fit/out/a.csv", "", make([]string, 51)
			for i := range c.Y {
				c.Y[i] = strings.Repeat("a", i+1)
			}
		}),
		"with one y": with(func(c *Chart) {
			c.Type, c.File, c.X, c.Y, c.Series = TypeLine, "fit/out/a.csv", "column:x", []string{"column:a", "column:b"}, "column:c"
		}),
		"only bars have":      with(func(c *Chart) { c.Goal = pipeline.GoalLowest }),
		"goal must be":        with(func(c *Chart) { c.Goal = "best" }),
		"title is too long":   with(func(c *Chart) { c.Title = strings.Repeat("t", 301) }),
		"inside 12 columns":   with(func(c *Chart) { c.Layout.X = 7 }),
		"no colors to choose": with(func(c *Chart) { c.Colors = map[string]string{"a": "#000000"} }),
		"must be #rrggbb":     with(func(c *Chart) { c.Type, c.X, c.Colors = TypeStacked, "", map[string]string{"a": "red"} }),
		"more than 60":        make([]Chart, 61),
	} {
		if err := check("e", Page{Charts: charts}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v; want %q", err, want)
		}
	}
	if err := check("e", Page{Description: strings.Repeat("d", 5001)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a long description = %v", err)
	}
	if err := check(" ", Page{Charts: ok}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no experiment = %v", err)
	}
}
