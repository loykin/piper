package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/loykin/piper/internal/experimentchart"
	piperMCP "github.com/loykin/piper/internal/mcp"
)

// chartSchema is an experimentchart.Chart, whose rules the service checks.
const chartSchema = `{"type":"object","properties":{` +
	`"id":{"type":"string","description":"Unique among the charts"},` +
	`"type":{"type":"string","enum":["bars","curve","scatter","stacked","grouped","pie","line","histogram","table","output"],"description":"bars: one metric, a bar per run, the best first. curve: every value of a metric over time, a line per run. scatter: a point per run. stacked and grouped: several metrics, a bar or a group of bars per run; stack shares of a whole. pie: metrics as parts of a whole, a pie per run. With file, a chart draws that table of every run instead: stacked, grouped or pie by the categories in x, line over a time or number in x, histogram of one column, table as it is; output shows a picture, a Markdown text or the outputs of the notebook cells tagged compare. Of a file only line with one y and no series puts the runs in one chart, up to 10; the others stand side by side, up to 6"},` +
	`"title":{"type":"string"},` +
	`"file":{"type":"string","description":"step/artifact/path that the runs kept: a CSV or TSV, or for output a .png, .jpg, .jpeg, .gif, .webp, .svg, .md or .ipynb. Rows are drawn as they are, so the step has to do the grouping"},` +
	`"y":{"type":"array","maxItems":50,"items":{"type":"string"},"description":"metric:step/metric; one, or up to 10 for stacked, grouped and pie. Of a file column:name; one for pie and histogram, up to 10 for stacked, grouped and line, and for table those to show or none for all"},` +
	`"x":{"type":"string","description":"scatter: metric:step/metric or param:step/parameter. curve: record or time. Of a file drawn as stacked, grouped, pie or line: column:name. Not for the others"},` +
	`"series":{"type":"string","description":"Of a file drawn as stacked, grouped or line with one y: column:name whose values are drawn apart"},` +
	`"goal":{"type":"string","enum":["lowest","highest"],"description":"bars: which end is best, if not as the pipeline declares it"},` +
	`"colors":{"type":"object","additionalProperties":{"type":"string"},"description":"stacked, grouped, pie, and line of a file: #rrggbb by name, for those that should not have the usual color. The name is the metric or column as in y, the value of the series column, or of a pie of a file the value of x. Runs drawn in one line chart have no colors"},` +
	`"layout":{"type":"object","description":"Place on a grid of 12 columns with rows of 30 pixels; 6 wide and 11 high is usual. Bars that need more height scroll: for stacked by category, a row per category and 4 more show all","properties":{"x":{"type":"integer"},"y":{"type":"integer"},"w":{"type":"integer"},"h":{"type":"integer"}},"required":["x","y","w","h"],"additionalProperties":false}` +
	`},"required":["id","type","y","layout"],"additionalProperties":false}`

type chartArgs struct {
	Experiment  string                  `json:"experiment"`
	Revision    string                  `json:"revision"`
	Description *string                 `json:"description"`
	Charts      []experimentchart.Chart `json:"charts"`
}

func readChartArgs(raw json.RawMessage) (chartArgs, error) {
	var a chartArgs
	if err := decode(raw, &a); err != nil {
		return a, err
	}
	if strings.TrimSpace(a.Experiment) == "" {
		return a, invalid("experiment is required")
	}
	return a, nil
}

func (q request) getCharts(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a, err := readChartArgs(raw)
	if err != nil {
		return nil, err
	}
	saved, err := q.Charts.Get(ctx, q.projectID, a.Experiment)
	if err != nil {
		return nil, internal("the page of the experiment", err)
	}
	if saved == nil {
		return piperMCP.TextResult("the page shows its default charts", map[string]any{"arranged": false, "charts": []experimentchart.Chart{}})
	}
	text := "the page shows its default charts"
	if saved.Charts != nil {
		text = fmt.Sprintf("%d chart(s)", len(saved.Charts))
	}
	return piperMCP.TextResult(text, struct {
		Arranged bool `json:"arranged"`
		*experimentchart.Response
	}{saved.Charts != nil, saved})
}

func (q request) saveCharts(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a, err := readChartArgs(raw)
	if err != nil {
		return nil, err
	}
	if a.Charts == nil && a.Description == nil {
		return nil, invalid("charts or description is required")
	}
	req := experimentchart.SaveRequest{Charts: a.Charts, Revision: a.Revision}
	if a.Description != nil {
		req.Description = *a.Description
	}
	// What is left out stays; the revision refuses the save if it changed since.
	if a.Charts == nil || a.Description == nil {
		present, err := q.Charts.Get(ctx, q.projectID, a.Experiment)
		if err != nil {
			return nil, internal("the page of the experiment", err)
		}
		if present != nil && a.Charts == nil {
			req.Charts = present.Charts
		}
		if present != nil && a.Description == nil {
			req.Description = present.Description
		}
	}
	saved, err := q.Charts.Save(ctx, q.projectID, a.Experiment, req, q.actor.ID)
	switch {
	case errors.Is(err, experimentchart.ErrChanged):
		return nil, fmt.Errorf("%w; read them again with piper_get_experiment_charts", err)
	case errors.Is(err, experimentchart.ErrInvalid):
		return nil, err
	case err != nil:
		return nil, internal("the page of the experiment", err)
	}
	return piperMCP.TextResult(fmt.Sprintf("saved the page with %d arranged chart(s)", len(saved.Charts)), saved)
}
