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
	`"type":{"type":"string","enum":["bars","curve","scatter","stacked","grouped"],"description":"bars: one metric, a bar per run, the best first. curve: every value of a metric over time, a line per run. scatter: a point per run. stacked and grouped: several metrics, a bar or a group of bars per run; stack shares of a whole"},` +
	`"title":{"type":"string"},` +
	`"y":{"type":"array","minItems":1,"maxItems":10,"items":{"type":"string"},"description":"metric:step/metric; one, or several for stacked and grouped"},` +
	`"x":{"type":"string","description":"scatter: metric:step/metric or param:step/parameter. curve: record or time. Not for the others"},` +
	`"goal":{"type":"string","enum":["lowest","highest"],"description":"bars: which end is best, if not as the pipeline declares it"},` +
	`"layout":{"type":"object","description":"Place on a grid of 12 columns with rows of 30 pixels; 6 wide and 11 high is usual","properties":{"x":{"type":"integer"},"y":{"type":"integer"},"w":{"type":"integer"},"h":{"type":"integer"}},"required":["x","y","w","h"],"additionalProperties":false}` +
	`},"required":["id","type","y","layout"],"additionalProperties":false}`

type chartArgs struct {
	Experiment string                  `json:"experiment"`
	Revision   string                  `json:"revision"`
	Charts     []experimentchart.Chart `json:"charts"`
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
		return nil, internal("the charts", err)
	}
	if saved == nil {
		return piperMCP.TextResult("the page shows its default charts", map[string]any{"arranged": false, "charts": []experimentchart.Chart{}})
	}
	return piperMCP.TextResult(fmt.Sprintf("%d chart(s)", len(saved.Charts)), struct {
		Arranged bool `json:"arranged"`
		*experimentchart.Response
	}{true, saved})
}

func (q request) saveCharts(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	a, err := readChartArgs(raw)
	if err != nil {
		return nil, err
	}
	if a.Charts == nil {
		return nil, invalid("charts is required")
	}
	saved, err := q.Charts.Save(ctx, q.projectID, a.Experiment, experimentchart.SaveRequest{Charts: a.Charts, Revision: a.Revision}, q.actor.ID)
	switch {
	case errors.Is(err, experimentchart.ErrChanged):
		return nil, fmt.Errorf("%w; read them again with piper_get_experiment_charts", err)
	case errors.Is(err, experimentchart.ErrInvalid):
		return nil, err
	case err != nil:
		return nil, internal("the charts", err)
	}
	return piperMCP.TextResult(fmt.Sprintf("saved %d chart(s)", len(saved.Charts)), saved)
}
