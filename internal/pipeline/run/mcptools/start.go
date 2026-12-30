package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&a); err != nil {
		return nil, invalid("arguments: %v", err)
	}
	if a.TemplateVersionID == "" {
		return nil, invalid("template_version_id is required")
	}
	r, err := q.Requests.Create(ctx, q.actor, q.projectID, runrequest.Ask{
		TemplateVersionID: a.TemplateVersionID, Experiment: a.Experiment, Runs: a.Runs, IdempotencyKey: a.IdempotencyKey,
	})
	return requestResult(r, err)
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
