package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	piperMCP "github.com/loykin/piper/internal/mcp"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/template"
)

type startArgs struct {
	TemplateVersionID string                `json:"template_version_id"`
	Experiment        string                `json:"experiment"`
	Runs              []template.SweepTrial `json:"runs"`
	IdempotencyKey    string                `json:"idempotency_key"`
}

func (q request) startRuns(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	var a startArgs
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if a.TemplateVersionID == "" {
		return nil, invalid("template_version_id is required")
	}
	// Before the runs are asked for: an error afterwards would make the agent ask again.
	unchecked, err := q.uncheckedParams(ctx, a)
	if err != nil {
		return nil, err
	}
	r, err := q.Requests.Create(ctx, q.actor, q.projectID, runrequest.Ask{
		TemplateVersionID: a.TemplateVersionID, Experiment: a.Experiment, Runs: a.Runs, IdempotencyKey: a.IdempotencyKey,
	})
	result, err := requestResult(r, err)
	if err != nil {
		return nil, err
	}
	if len(unchecked) == 0 {
		return result, nil
	}
	return piperMCP.TextResult(result.Content[0].Text+"; the template neither declares nor has these parameters, so nothing checked them: "+strings.Join(unchecked, ", "), struct {
		runrequest.Response
		UncheckedParams []string `json:"unchecked_params"`
	}{runrequest.NewResponse(r), unchecked})
}

// uncheckedParams names the parameters asked for that the template does not
// have. One that declares its parameters refused them already.
func (q request) uncheckedParams(ctx context.Context, a startArgs) ([]string, error) {
	t, err := q.Templates.Get(ctx, q.projectID, a.TemplateVersionID)
	if err != nil {
		return nil, internal("the template", err)
	}
	if t == nil {
		return nil, nil // deleted since
	}
	pl, err := pipeline.Parse([]byte(t.YAML))
	if err != nil {
		return nil, internal("the template", err)
	}
	all := map[string]any{}
	for _, trial := range a.Runs {
		for name := range trial.Params {
			all[name] = nil
		}
	}
	return pl.UnknownParams(all), nil
}

func (q request) saveTemplate(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	var a struct {
		YAML     string `json:"yaml"`
		VolumeID string `json:"volume_id"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	t, err := q.SaveTemplate(ctx, q.projectID, template.Submission{YAML: a.YAML, VolumeID: a.VolumeID, CreatedBy: q.actor.ID, ClientID: q.actor.ClientID})
	for _, refused := range []error{template.ErrInvalid, template.ErrVersionExists, template.ErrVolumeNotFound} {
		if errors.Is(err, refused) {
			return nil, err
		}
	}
	if err != nil {
		slog.Error("mcp template save failed", "project_id", q.projectID, "err", err)
		return nil, errors.New("the template could not be saved; the server log says why")
	}
	saved := template.NewTemplateResponse(t)
	saved.YAML = "" // the caller has it
	return piperMCP.TextResult(fmt.Sprintf("saved %s version %d as %s; piper_start_runs takes this id", t.Name, t.Version, t.ID), saved)
}

func (q request) getRequest(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	id, err := readID(raw)
	if err != nil {
		return nil, err
	}
	return requestResult(q.Requests.Get(ctx, q.projectID, id))
}

func (q request) cancelRequest(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	id, err := readID(raw)
	if err != nil {
		return nil, err
	}
	return requestResult(q.Requests.Cancel(ctx, q.actor, q.projectID, id))
}

// requestResult says what became of a request. Only refusals keep their text.
func requestResult(r *runrequest.Request, err error) (*piperMCP.ToolCallResult, error) {
	if err != nil {
		for _, refusal := range []error{
			pipeline.ErrInvalidRunInput, runrequest.ErrNotFound, runrequest.ErrForbidden, runrequest.ErrKeyReused,
			runrequest.ErrDisabled, runrequest.ErrTooMany, runrequest.ErrDecided,
		} {
			if errors.Is(err, refusal) {
				return nil, err
			}
		}
		return nil, internal("the run request", err)
	}
	text := fmt.Sprintf("run request %s is %s", r.ID, r.Status)
	switch r.Status {
	case runrequest.StatusAwaitingApproval:
		text += "; a project admin must approve it before anything runs"
	case runrequest.StatusFailed:
		text += ": " + r.Error
	}
	return piperMCP.TextResult(text, runrequest.NewResponse(r))
}

func (q request) cancelRun(ctx context.Context, raw json.RawMessage) (*piperMCP.ToolCallResult, error) {
	id, err := readID(raw)
	if err != nil {
		return nil, err
	}
	r, err := q.run(ctx, id)
	if err != nil {
		return nil, err
	}
	status := r.Status
	if status == run.StatusRunning {
		if err := q.Cancel(ctx, q.projectID, id); err != nil {
			return nil, internal("the run", err)
		}
		status = run.StatusCanceled
	}
	return piperMCP.TextResult("run "+id+": "+status, run.RunStatusResponse{Status: status})
}
