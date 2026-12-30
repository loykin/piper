package runrequest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/template"
)

// maxAwaiting keeps an agent from filling the list an admin has to read.
const maxAwaiting = 100

// Start is what the run lifecycle is asked to start.
type Start struct {
	TemplateVersionID string
	Experiment        string
	Runs              []template.SweepTrial
	OperationID       string // the request's ID: starting it again starts nothing twice
}

// Deps are the service's collaborators.
type Deps struct {
	Repo      Repository
	Templates template.Repository
	// Policy is the project's execution policy, the one notebook executions follow.
	Policy func(ctx context.Context, projectID string) (string, error)
	// Check says why these runs could not start, without starting any.
	Check func(ctx context.Context, projectID string, s Start) error
	Start func(ctx context.Context, projectID string, s Start) ([]string, error)
}

// Service takes, decides and starts requests.
type Service struct {
	deps Deps
	// ctx ends when the server stops; a caller that leaves does not stop a start.
	ctx context.Context
}

// NewService builds the service; ctx is the server's.
func NewService(ctx context.Context, deps Deps) *Service {
	return &Service{deps: deps, ctx: ctx}
}

// Actor is who asks, and through which MCP client.
type Actor struct {
	ID       string
	ClientID string
	Role     security.ProjectRole
}

// Ask is what an MCP client asks for.
type Ask struct {
	TemplateVersionID string
	Experiment        string
	Runs              []template.SweepTrial
	IdempotencyKey    string
}

// Create checks what is asked and starts it, or leaves it to an admin. The
// same key and content returns the first request.
func (s *Service) Create(ctx context.Context, actor Actor, projectID string, ask Ask) (*Request, error) {
	ask.Experiment = strings.TrimSpace(ask.Experiment)
	switch {
	case len(ask.IdempotencyKey) > execution.MaxIdempotencyKeyLen:
		return nil, pipeline.InvalidRunInput(fmt.Errorf("idempotency_key exceeds %d characters", execution.MaxIdempotencyKeyLen))
	case len(ask.Runs) == 0:
		return nil, pipeline.InvalidRunInput(errors.New("runs must not be empty"))
	case len(ask.Runs) > template.MaxSweepRuns:
		return nil, pipeline.InvalidRunInput(fmt.Errorf("a request starts at most %d runs, got %d", template.MaxSweepRuns, len(ask.Runs)))
	case len(ask.Runs) > 1 && ask.Experiment == "":
		return nil, pipeline.InvalidRunInput(errors.New("several runs need an experiment name"))
	}
	for i := range ask.Runs {
		if ask.Runs[i].Params == nil {
			ask.Runs[i].Params = map[string]any{}
		}
	}
	runs, err := json.Marshal(ask.Runs)
	if err != nil {
		return nil, err
	}
	replay := func() (*Request, error) {
		prev, err := s.deps.Repo.FindByKey(ctx, projectID, actor.ID, ask.IdempotencyKey)
		if prev != nil && (prev.TemplateVersionID != ask.TemplateVersionID || prev.Experiment != ask.Experiment || prev.RunsJSON != string(runs)) {
			return nil, ErrKeyReused
		}
		return prev, err
	}
	if ask.IdempotencyKey != "" {
		if prev, err := replay(); prev != nil || err != nil {
			return prev, err
		}
	}

	policy, err := s.deps.Policy(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if policy == execution.PolicyDisabled {
		return nil, ErrDisabled
	}
	t, err := s.deps.Templates.Get(ctx, projectID, ask.TemplateVersionID)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, pipeline.InvalidRunInput(fmt.Errorf("template version %q not found", ask.TemplateVersionID))
	}
	now := time.Now().UTC()
	r := &Request{
		ProjectID: projectID, ID: uuid.NewString(), TemplateVersionID: t.ID, TemplateName: t.Name, TemplateVersion: t.Version,
		Experiment: ask.Experiment, RunsJSON: string(runs), RunIDsJSON: "[]", Status: StatusAwaitingApproval,
		RequestedBy: actor.ID, ClientID: actor.ClientID, IdempotencyKey: ask.IdempotencyKey, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.deps.Check(ctx, projectID, Start{TemplateVersionID: t.ID, Experiment: r.Experiment, Runs: ask.Runs}); err != nil {
		return nil, err
	}
	if policy == execution.PolicyAllowed {
		r.Status = StatusStarting
	} else if waiting, err := s.deps.Repo.Count(ctx, projectID, StatusAwaitingApproval); err != nil {
		return nil, err
	} else if waiting >= maxAwaiting {
		return nil, ErrTooMany
	}
	if err := s.deps.Repo.Create(ctx, r); err != nil {
		if errors.Is(err, ErrKeyReused) {
			return replay() // the same request, sent twice at once
		}
		return nil, err
	}
	if r.Status == StatusStarting {
		return s.start(ctx, r)
	}
	return r, nil
}

// start starts r's runs as the requester's and records how that went. When the
// server stops meanwhile, r stays starting and Recover continues it.
func (s *Service) start(ctx context.Context, r *Request) (*Request, error) {
	if s.ctx.Err() != nil {
		return nil, s.ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	runCtx := security.WithIdentity(project.WithContext(ctx, project.Context{ID: r.ProjectID, Role: security.ProjectRoleMember}), &security.Identity{ID: r.RequestedBy})

	runs, err := r.trials()
	var ids []string
	if err == nil {
		ids, err = s.deps.Start(runCtx, r.ProjectID, Start{TemplateVersionID: r.TemplateVersionID, Experiment: r.Experiment, Runs: runs, OperationID: r.ID})
	}
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r.Status, r.UpdatedAt = StatusStarted, time.Now().UTC()
	switch {
	case errors.Is(err, pipeline.ErrInvalidRunInput):
		r.Status, r.Error = StatusFailed, err.Error()
	case err != nil:
		slog.Error("run request could not start", "project_id", r.ProjectID, "request_id", r.ID, "err", err)
		r.Status, r.Error = StatusFailed, "the runs could not start; the server log says why"
	default:
		raw, _ := json.Marshal(ids)
		r.RunIDsJSON = string(raw)
	}
	if _, err := s.deps.Repo.Move(ctx, StatusStarting, r); err != nil {
		return nil, err
	}
	return r, nil
}

// Get returns one request.
func (s *Service) Get(ctx context.Context, projectID, id string) (*Request, error) {
	r, err := s.deps.Repo.Get(ctx, projectID, id)
	if err == nil && r == nil {
		err = ErrNotFound
	}
	return r, err
}

// List returns a page of requests, newest first, and how many there are.
func (s *Service) List(ctx context.Context, projectID string, limit, offset int) ([]*Request, int, error) {
	list, err := s.deps.Repo.List(ctx, projectID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.deps.Repo.Count(ctx, projectID, "")
	return list, total, err
}

// decide moves a waiting request to status, once.
func (s *Service) decide(ctx context.Context, r *Request, actor Actor, status string) error {
	now := time.Now().UTC()
	r.Status, r.DecidedBy, r.DecidedAt, r.UpdatedAt = status, actor.ID, &now, now
	moved, err := s.deps.Repo.Move(ctx, StatusAwaitingApproval, r)
	if err != nil {
		return err
	}
	if !moved {
		current, err := s.Get(ctx, r.ProjectID, r.ID)
		if err != nil {
			return err
		}
		return fmt.Errorf("%w (it is %s)", ErrDecided, current.Status)
	}
	return nil
}

// Approve starts a waiting request. The caller must be an admin.
func (s *Service) Approve(ctx context.Context, actor Actor, projectID, id string) (*Request, error) {
	r, err := s.Get(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if err := s.decide(ctx, r, actor, StatusStarting); err != nil {
		return nil, err
	}
	return s.start(ctx, r)
}

// Deny ends a waiting request. The caller must be an admin.
func (s *Service) Deny(ctx context.Context, actor Actor, projectID, id string) (*Request, error) {
	r, err := s.Get(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	return r, s.decide(ctx, r, actor, StatusDenied)
}

// Cancel takes a waiting request back: the requester's own, or any for an admin.
func (s *Service) Cancel(ctx context.Context, actor Actor, projectID, id string) (*Request, error) {
	r, err := s.Get(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if actor.Role < security.ProjectRoleAdmin && (actor.ID == "" || actor.ID != r.RequestedBy) {
		return nil, ErrForbidden
	}
	return r, s.decide(ctx, r, actor, StatusCancelled)
}

// Recover continues the requests a stopped server was starting. Runs that
// exist already are not started again.
func (s *Service) Recover(ctx context.Context) error {
	list, err := s.deps.Repo.ListStarting(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if _, err := s.start(ctx, r); err != nil {
			slog.Warn("run request recovery failed", "project_id", r.ProjectID, "request_id", r.ID, "err", err)
		}
	}
	return nil
}
