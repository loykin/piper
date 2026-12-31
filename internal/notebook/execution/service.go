package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/security"
)

// Project-level notebook_execution.mcp_policy values (design doc §9.3).
// Despite the "mcp_" prefix inherited from the design doc's field name,
// this phase enforces the gate for REST-originated execution requests too
// (no MCP caller exists yet) — see the CreateExecution doc comment.
const (
	PolicyDisabled         = "disabled"
	PolicyApprovalRequired = "approval_required"
	PolicyAllowed          = "allowed"
)

// ErrForbidden is returned when actor lacks ownership/role to act on a
// resource it otherwise has read access to (e.g. a member trying to cancel
// another member's execution — design doc §9.1: "cancelling others' executions" is
// admin-only). The REST handler maps this to 403.
var ErrForbidden = errors.New("execution: forbidden")

// Actor identifies who is calling into Service — the identity/role Home's
// own middleware already resolved for this request (mirrors
// internal/pipeline/run/handler.go's authFrom). Service is HTTP-framework-free
// (design doc §4.1), so this is a plain struct rather than reading Gin
// context directly.
type Actor struct {
	ID   string
	Role security.ProjectRole
	// ClientID identifies the calling REST/UI source (or, in a later MCP
	// phase, the MCP client) for audit purposes (design doc §13.2).
	ClientID string
}

// CellEdit describes a single-cell execution request (design doc §6.2).
type CellEdit struct {
	Mode   string // CellEditAppend | CellEditReplace
	Code   string
	CellID string // required for CellEditReplace
}

// CreateExecutionRequest is the input to Service.CreateExecution.
type CreateExecutionRequest struct {
	Kind            string // KindNotebook | KindCell
	Path            string
	Edit            *CellEdit // required for KindCell
	CreateIfMissing bool
}

// Deps are Service's constructor dependencies.
type Deps struct {
	Repo      Repository
	Notebooks notebook.Repository
	Gateway   NotebookGateway
	Events    event.Publisher
	Limits    Limits
	// PolicyDefault is the system-wide notebook_execution.mcp_policy used
	// when a project has no override row (Repo.GetExecutionPolicy returns
	// ""). Defaults to PolicyApprovalRequired if empty, matching the
	// design doc's documented default.
	PolicyDefault string
	// Now and NewID are overridable for tests; default to time.Now().UTC
	// and uuid.NewString.
	Now   func() time.Time
	NewID func() string
}

// Service implements the domain logic and state transitions for Notebook
// executions (design doc §4.1's execution.Service).
// It holds no Gin or MCP type.
type Service struct {
	deps      Deps
	scheduler *Scheduler
	bgCtx     context.Context
	inflight  sync.Map // execution ID -> context.CancelFunc, running executions only
	wg        sync.WaitGroup
}

// NewService constructs a Service. bgCtx is a long-lived context (Piper's
// own p.ctx, cancelled on Close) that outlives any single HTTP request —
// execution runs asynchronously in a goroutine derived from bgCtx, not from
// the context of the HTTP call that created it, since that call's context
// is cancelled the moment the 201 response is written (design doc §4's
// principle 4: "create the execution resource and return execution_id immediately").
func NewService(bgCtx context.Context, deps Deps) *Service {
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}
	if deps.NewID == nil {
		deps.NewID = uuid.NewString
	}
	if deps.PolicyDefault == "" {
		deps.PolicyDefault = PolicyApprovalRequired
	}
	return &Service{deps: deps, scheduler: NewScheduler(deps.Limits), bgCtx: bgCtx}
}

// Shutdown waits (up to ctx's deadline) for in-flight execution goroutines
// to observe cancellation of bgCtx and return. Callers should cancel bgCtx
// before calling Shutdown.
func (s *Service) Shutdown(ctx context.Context) {
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *Service) publish(projectID, eventType string, fields map[string]any) {
	if s.deps.Events == nil {
		return
	}
	s.deps.Events.Publish(event.New(projectID, eventType, fields))
}

func execFields(e *NotebookExecution) map[string]any {
	return map[string]any{
		"execution_id": e.ID,
		"notebook":     e.NotebookName,
		"kind":         e.Kind,
		"status":       e.Status,
		"current_cell": e.CurrentCell,
		"total_cells":  e.TotalCells,
		"error_code":   e.ErrorCode,
	}
}

func (s *Service) checkOwnership(actor Actor, ownerID string) error {
	if actor.Role >= security.ProjectRoleAdmin {
		return nil
	}
	if ownerID != "" && actor.ID == ownerID {
		return nil
	}
	return ErrForbidden
}

// ProjectPolicy returns the effective policy of projectID.
func (s *Service) ProjectPolicy(ctx context.Context, projectID string) (ExecutionPolicy, error) {
	p, err := s.deps.Repo.GetExecutionPolicy(ctx, projectID)
	if err != nil {
		return p, fmt.Errorf("execution: resolve policy: %w", err)
	}
	if p.MCPPolicy == "" {
		p.MCPPolicy = s.deps.PolicyDefault
	}
	return p, nil
}

// ArtifactContents says whether agents may read what is in the project's artifacts.
func (s *Service) ArtifactContents(ctx context.Context, projectID string) (bool, error) {
	p, err := s.ProjectPolicy(ctx, projectID)
	return p.ArtifactContents, err
}

// GetPolicy returns the effective notebook_execution.mcp_policy for projectID.
func (s *Service) GetPolicy(ctx context.Context, projectID string) (string, error) {
	p, err := s.ProjectPolicy(ctx, projectID)
	return p.MCPPolicy, err
}

// Limits exposes the configured design doc §11.1 concurrency/size limits —
// notably InlineOutputBytes and FileReadBytes, which a later MCP phase
// layer (internal/notebook/execution/mcp) needs to decide whether a resource
// read should inline its content or return a piper:// resource link instead
// (design doc §8.3), without duplicating the limit as a second hardcoded
// constant that could drift from what this Service was actually configured
// with.
func (s *Service) Limits() Limits { return s.scheduler.Limits() }

// SetPolicy changes the project-level policy. Callers must already have
// enforced admin role (design doc §9.1: "managing MCP policy and unattended execution permissions" is
// admin-only) via the REST route's middleware — Service does not re-check
// role here since Actor isn't threaded through (there's no ownership
// concept for a project-wide setting).
func (s *Service) SetPolicy(ctx context.Context, actor Actor, projectID string, change ExecutionPolicyChange) error {
	switch change.MCPPolicy {
	case PolicyDisabled, PolicyApprovalRequired, PolicyAllowed:
	case "":
		if change.ArtifactContents == nil {
			return newErr(ErrCodePathInvalid, false, "mcp_policy or artifact_contents is required")
		}
	default:
		return newErr(ErrCodePathInvalid, false, "mcp_policy must be disabled, approval_required, or allowed")
	}
	return s.deps.Repo.SetExecutionPolicy(ctx, projectID, change, actor.ID)
}

func validateNotebookPath(p string) (string, error) {
	clean, err := notebook.CleanWorkspacePath(p)
	if err != nil {
		return "", newErr(ErrCodePathInvalid, false, "invalid path: %v", err)
	}
	if clean == "" || !strings.HasSuffix(clean, ".ipynb") {
		return "", newErr(ErrCodePathInvalid, false, "path must be a non-empty .ipynb path")
	}
	return clean, nil
}

func (s *Service) getRunningServer(ctx context.Context, projectID, notebookName string) (*notebook.NotebookServer, error) {
	server, err := s.deps.Notebooks.Get(ctx, projectID, notebookName)
	if err != nil {
		return nil, fmt.Errorf("execution: get notebook server: %w", err)
	}
	if server == nil {
		return nil, ErrNotFound
	}
	if server.Status != notebook.StatusRunning {
		return nil, newErr(ErrCodeNotebookNotRunning, false, "notebook server %q is not running, it is %s", notebookName, server.Status)
	}
	return server, nil
}

func isCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// --- Executions ----------------------------------------------------------

func hashCreateRequest(req CreateExecutionRequest) string {
	type canon struct {
		Kind            string `json:"kind"`
		Path            string `json:"path"`
		EditMode        string `json:"edit_mode,omitempty"`
		EditCode        string `json:"edit_code,omitempty"`
		EditCellID      string `json:"edit_cell_id,omitempty"`
		CreateIfMissing bool   `json:"create_if_missing"`
	}
	c := canon{Kind: req.Kind, Path: req.Path, CreateIfMissing: req.CreateIfMissing}
	if req.Edit != nil {
		c.EditMode, c.EditCode, c.EditCellID = req.Edit.Mode, req.Edit.Code, req.Edit.CellID
	}
	raw, _ := json.Marshal(c)
	return SHA256Hex(raw)
}

func resultPathFor(id string) string {
	return ".piper/executions/" + id + "/result.ipynb"
}

// CreateExecution creates a new NotebookExecution (design doc §6.1/§6.2/§7.3).
// Its caller is the MCP execute tools (internal/notebook/execution/mcp).
//
// Approval gate (notebook_execution.mcp_policy, project override falling
// back to the system default): "disabled" rejects the request outright;
// "approval_required" creates an awaiting_approval row for any actor,
// including an admin caller (admin still has to call Approve, which keeps
// a real audit trail of who approved what and when — see §13.2); "allowed"
// queues immediately.
func (s *Service) CreateExecution(ctx context.Context, actor Actor, projectID, notebookName string, req CreateExecutionRequest, idempotencyKey string) (exec *NotebookExecution, replayed bool, err error) {
	if len(idempotencyKey) > MaxIdempotencyKeyLen {
		return nil, false, newErr(ErrCodePathInvalid, false, "idempotency key exceeds %d characters", MaxIdempotencyKeyLen)
	}
	cleanPath, err := validateNotebookPath(req.Path)
	if err != nil {
		return nil, false, err
	}
	if req.Kind != KindNotebook && req.Kind != KindCell {
		return nil, false, newErr(ErrCodePathInvalid, false, "kind must be %q or %q", KindNotebook, KindCell)
	}
	if req.Kind == KindCell {
		if req.Edit == nil || (req.Edit.Mode != CellEditAppend && req.Edit.Mode != CellEditReplace) {
			return nil, false, newErr(ErrCodePathInvalid, false, "cell execution requires edit.mode append or replace")
		}
		if req.Edit.Mode == CellEditReplace && strings.TrimSpace(req.Edit.CellID) == "" {
			return nil, false, newErr(ErrCodePathInvalid, false, "replace mode requires edit.cell_id")
		}
		if strings.TrimSpace(req.Edit.Code) == "" {
			return nil, false, newErr(ErrCodePathInvalid, false, "edit.code is required")
		}
	}

	requestHash := hashCreateRequest(req)
	if idempotencyKey != "" {
		existing, ferr := s.deps.Repo.FindExecutionByIdempotencyKey(ctx, projectID, notebookName, actor.ID, idempotencyKey)
		if ferr != nil {
			return nil, false, ferr
		}
		if existing != nil {
			if existing.RequestHash != requestHash {
				return nil, false, ErrConflict
			}
			return existing, true, nil
		}
	}

	server, err := s.getRunningServer(ctx, projectID, notebookName)
	if err != nil {
		return nil, false, err
	}

	policy, err := s.GetPolicy(ctx, projectID)
	if err != nil {
		return nil, false, err
	}
	if policy == PolicyDisabled {
		return nil, false, newErr(ErrCodeApprovalRequired, false, "notebook execution is disabled for this project")
	}

	id := s.deps.NewID()
	now := s.deps.Now()
	exec = &NotebookExecution{
		ID:             id,
		ProjectID:      projectID,
		NotebookName:   notebookName,
		NotebookPath:   cleanPath,
		ResultPath:     resultPathFor(id),
		Kind:           req.Kind,
		RequestedBy:    actor.ID,
		ClientID:       actor.ClientID,
		IdempotencyKey: idempotencyKey,
		RequestHash:    requestHash,
		QueuedAt:       now,
		UpdatedAt:      now,
	}

	if req.Kind == KindNotebook {
		doc, _, rerr := s.deps.Gateway.ReadNotebook(ctx, server, cleanPath)
		if rerr != nil {
			return nil, false, rerr
		}
		exec.SourceSHA256 = sourceHash(doc, doc.CodeCellIndexes())
	} else {
		if err := s.stageCellExecution(ctx, server, exec, req); err != nil {
			return nil, false, err
		}
	}

	if policy == PolicyApprovalRequired {
		exec.Status = StatusAwaitingApproval
	} else {
		if err := s.scheduler.checkQueueAdmission(ctx, s.deps.Repo, projectID); err != nil {
			return nil, false, err
		}
		exec.Status = StatusQueued
	}

	if err := s.deps.Repo.CreateExecution(ctx, exec); err != nil {
		return nil, false, err
	}
	if exec.Status == StatusQueued {
		s.publish(projectID, "notebook.execution.queued", execFields(exec))
		// dispatch mutates the record it's given in place as the run
		// progresses (status, current_cell, ...). exec itself is about to
		// be returned to the caller, who may keep reading it after this
		// call returns — dispatch must run against its own copy so the
		// background goroutine and the caller never touch the same struct
		// concurrently.
		running := *exec
		s.dispatch(&running)
	}
	return exec, false, nil
}

// stageCellExecution stages the one cell of a "cell" kind execution (design
// doc §6.2) at exec.ResultPath, before either approval or scheduling. The code
// has to survive a Piper restart while it waits for approval and is not copied
// into the DB (§5.3), so it waits where its result will be; loadCode reads it
// from there. The notebook itself is not touched until the cell has run
// (writeBack).
func (s *Service) stageCellExecution(ctx context.Context, server *notebook.NotebookServer, exec *NotebookExecution, req CreateExecutionRequest) error {
	doc, hash, err := s.deps.Gateway.ReadNotebook(ctx, server, exec.NotebookPath)
	if err != nil {
		if !req.CreateIfMissing || !isCode(err, ErrCodePathInvalid) {
			return err
		}
		doc, hash = jupyter.EmptyNotebook(), ""
	}
	exec.EditMode = req.Edit.Mode

	staged := jupyter.EmptyNotebook()
	switch req.Edit.Mode {
	case CellEditAppend:
		exec.CellIndex = len(doc.Cells)
		exec.BaseContentHash = hash
		staged.AppendCodeCell("piper-"+uuid.NewString(), req.Edit.Code)
	case CellEditReplace:
		exec.CellIndex = doc.CodeCell(req.Edit.CellID)
		if exec.CellIndex < 0 {
			return newErr(ErrCodePathInvalid, false, "cell %q not found", req.Edit.CellID)
		}
		exec.BaseContentHash = sourceHash(doc, []int{exec.CellIndex})
		staged.AppendCodeCell(req.Edit.CellID, req.Edit.Code)
	}
	exec.SourceSHA256 = sourceHash(staged, staged.CodeCellIndexes())

	if err := s.deps.Gateway.SaveNotebook(ctx, server, exec.ResultPath, staged); err != nil {
		return err
	}
	exec.TotalCells = 1
	return nil
}

// GetExecution returns one execution by ID.
func (s *Service) GetExecution(ctx context.Context, projectID, id string) (*NotebookExecution, error) {
	e, err := s.deps.Repo.GetExecution(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, ErrNotFound
	}
	return e, nil
}

// GetExecutionForNotebook resolves an execution through the notebook named in
// the route. Execution history is viewer-readable by design, so this enforces
// parent-resource identity without adding an ownership restriction.
func (s *Service) GetExecutionForNotebook(ctx context.Context, projectID, notebookName, id string) (*NotebookExecution, error) {
	exec, err := s.GetExecution(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if exec.NotebookName != notebookName {
		return nil, ErrNotFound
	}
	return exec, nil
}

// ListExecutions returns a page of execution history plus the total count
// (for the X-Total-Count header, matching the rest of this codebase's list
// endpoints).
func (s *Service) ListExecutions(ctx context.Context, projectID, notebookName string, limit, offset int) ([]*NotebookExecution, int, error) {
	list, err := s.deps.Repo.ListExecutions(ctx, projectID, notebookName, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.deps.Repo.CountExecutions(ctx, projectID, notebookName)
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// CancelExecution cancels a not-yet-terminal execution (design doc §6.3, §7.3).
// notebookName enforces parent-resource identity the same way
// GetExecutionForNotebook does.
func (s *Service) CancelExecution(ctx context.Context, actor Actor, projectID, notebookName, id string) error {
	exec, err := s.GetExecution(ctx, projectID, id)
	if err != nil {
		return err
	}
	if exec.NotebookName != notebookName {
		return ErrNotFound
	}
	if err := s.checkOwnership(actor, exec.RequestedBy); err != nil {
		return err
	}
	switch exec.Status {
	case StatusAwaitingApproval:
		now := s.deps.Now()
		exec.Status = StatusCancelled
		exec.ErrorCode = ErrCodeExecutionCancelled
		exec.FinishedAt = &now
		exec.UpdatedAt = now
		if err := s.deps.Repo.UpdateExecution(ctx, exec); err != nil {
			return err
		}
		s.publish(projectID, "notebook.execution.cancelled", execFields(exec))
		return nil
	case StatusQueued, StatusRunning, StatusCancelling:
		// runExecution owns the row from dispatch on and records the outcome.
		if cancel, ok := s.inflight.Load(id); ok {
			cancel.(context.CancelFunc)()
		}
		return nil
	default:
		return newErr(ErrCodeStatusConflict, false, "this execution has already ended (%s); there is nothing to cancel", exec.Status)
	}
}

func errNotAwaitingApproval(exec *NotebookExecution) error {
	return newErr(ErrCodeStatusConflict, false, "this execution is no longer waiting for approval (it is %s)", exec.Status)
}

// ApproveExecution moves an awaiting_approval execution to queued and
// schedules it (design doc §7.3, admin role). notebookName enforces
// parent-resource identity the same way GetExecutionForNotebook does.
func (s *Service) ApproveExecution(ctx context.Context, actor Actor, projectID, notebookName, id string) error {
	exec, err := s.GetExecution(ctx, projectID, id)
	if err != nil {
		return err
	}
	if exec.NotebookName != notebookName {
		return ErrNotFound
	}
	if exec.Status != StatusAwaitingApproval {
		return errNotAwaitingApproval(exec)
	}
	if err := s.scheduler.checkQueueAdmission(ctx, s.deps.Repo, projectID); err != nil {
		return err
	}
	now := s.deps.Now()
	exec.Status = StatusQueued
	exec.ApprovedBy = actor.ID
	exec.ApprovedAt = &now
	exec.UpdatedAt = now
	if err := s.deps.Repo.UpdateExecution(ctx, exec); err != nil {
		return err
	}
	s.publish(projectID, "notebook.execution.queued", execFields(exec))
	s.dispatch(exec)
	return nil
}

// DenyExecution moves an awaiting_approval execution to cancelled (design
// doc §7.3, admin role). notebookName enforces parent-resource identity the
// same way GetExecutionForNotebook does.
func (s *Service) DenyExecution(ctx context.Context, actor Actor, projectID, notebookName, id string) error {
	exec, err := s.GetExecution(ctx, projectID, id)
	if err != nil {
		return err
	}
	if exec.NotebookName != notebookName {
		return ErrNotFound
	}
	if exec.Status != StatusAwaitingApproval {
		return errNotAwaitingApproval(exec)
	}
	now := s.deps.Now()
	exec.Status = StatusCancelled
	exec.DeniedBy = actor.ID
	exec.DeniedAt = &now
	exec.FinishedAt = &now
	exec.ErrorCode = ErrCodeApprovalDenied
	exec.UpdatedAt = now
	if err := s.deps.Repo.UpdateExecution(ctx, exec); err != nil {
		return err
	}
	s.publish(projectID, "notebook.execution.cancelled", execFields(exec))
	return nil
}

// dispatch launches the async runner for a queued execution, deriving its
// context from Service's long-lived background context — never from the
// context of the HTTP call that reached CreateExecution/ApproveExecution.
func (s *Service) dispatch(exec *NotebookExecution) {
	runCtx, cancel := context.WithCancel(s.bgCtx)
	s.inflight.Store(exec.ID, cancel)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.inflight.Delete(exec.ID)
		defer cancel()
		s.runExecution(runCtx, exec)
	}()
}
