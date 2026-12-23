package execution

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// Handler is the Gin REST handler for design doc §7's Contents, Kernel
// sessions, and Executions API. It only calls into Service — never touches
// a Repository or NotebookGateway directly (design doc §4.1's dependency
// direction).
//
// Responses carry actor ids only (requested_by, approved_by, denied_by).
// This handler runs on the execution plane, which reads no user directory;
// the UI resolves names from the project's members on the control plane
// (docs/design/control-execution-split.md §7).
type Handler struct {
	svc *Service
}

// NewHandler constructs a Handler.
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func currentProjectID(c *gin.Context) string {
	pctx, _ := project.FromContext(c.Request.Context())
	return pctx.ID
}

// actorFrom builds the Actor Service receives from the identity/role
// Home's own middleware already resolved for this request — the same
// pattern internal/pipeline/run/handler.go's authFrom uses. ClientID is fixed to
// "rest" in this phase; a later MCP phase will thread through the real MCP
// client identifier instead.
func actorFrom(c *gin.Context) Actor {
	pctx, _ := project.FromContext(c.Request.Context())
	actor := Actor{Role: pctx.Role, ClientID: "rest"}
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		actor.ID = identity.ID
	}
	return actor
}

// RegisterRoutes mounts design doc §7's routes onto rg (a project-scoped
// router group already carrying :project_id and at least viewer role —
// see internal/notebook/handler.go's RegisterRoutes for the sibling convention
// this mirrors). Also mounts a project-level notebook-execution-policy pair
// of routes (GET viewer, PUT admin) — the simplest config surface for
// design doc §9.3's notebook_execution.mcp_policy override; see the design
// doc §9.3 comment on Service.SetPolicy for why this isn't in the doc's own
// §7 API table.
func (h *Handler) RegisterRoutes(routes project.RoleRoutes) {
	// Contents (§7.1) and execution history/status (§7.3) are readable at
	// viewer. Kernel sessions (§7.2) are member-and-up for every verb,
	// including GET/list — unlike executions, the design doc's RBAC table
	// does not grant viewer any kernel-session visibility.
	routes.Viewer.GET("/notebooks/:name/contents", h.listContents)
	routes.Viewer.GET("/notebooks/:name/documents", h.getDocument)
	// Executions are created only by MCP tools (piper_execute_notebook /
	// piper_execute_cell — the feature exists for AI agents), addressed by id
	// alone, and listed project-wide, optionally filtered with ?notebook=.
	// REST reviews and controls them: approve/deny/cancel below.
	routes.Viewer.GET("/notebook-executions", h.listProjectExecutions)
	routes.Viewer.GET("/notebook-executions/:id", h.getExecution)
	routes.Viewer.GET("/notebook-executions/:id/code", h.getExecutionCode)
	routes.Viewer.GET("/notebook-execution-policy", h.getPolicy)

	routes.Member.PUT("/notebooks/:name/documents", h.putDocument)
	routes.Member.GET("/notebooks/:name/kernel-sessions", h.listKernelSessions)
	routes.Member.GET("/notebooks/:name/kernel-sessions/:id", h.getKernelSession)
	routes.Member.POST("/notebooks/:name/kernel-sessions", h.createKernelSession)
	routes.Member.POST("/notebooks/:name/kernel-sessions/:id/interrupt", h.interruptKernelSession)
	routes.Member.POST("/notebooks/:name/kernel-sessions/:id/restart", h.restartKernelSession)
	routes.Member.DELETE("/notebooks/:name/kernel-sessions/:id", h.closeKernelSession)
	// Cancel's minimum route role is member — design doc §9.1 grants
	// "cancel your own execution" to member and reserves cancelling *another actor's*
	// execution for admin; that ownership distinction is enforced inside
	// Service.CancelExecution (checkOwnership), not by the route's role
	// floor, the same split pattern kernel-session interrupt/restart/close
	// already uses above.
	routes.Member.POST("/notebook-executions/:id/cancel", h.cancelExecution)

	routes.Admin.POST("/notebook-executions/:id/approve", h.approveExecution)
	routes.Admin.POST("/notebook-executions/:id/deny", h.denyExecution)
	routes.Admin.PUT("/notebook-execution-policy", h.setPolicy)
}

// --- error envelope --------------------------------------------------

// writeExecutionError maps a Service error to the
// {"error":...,"code":...,"retryable":...} envelope convention
// internal/pipeline/run/handler.go's writeMemberError and
// internal/memberclient/errors.go use elsewhere in this codebase.
func writeExecutionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrForbidden):
		httpx.Error(c, http.StatusForbidden, err.Error())
	case errors.Is(err, ErrLimitExceeded):
		c.JSON(http.StatusTooManyRequests, httpx.ErrorResponse{Error: err.Error(), Code: ErrCodeRuntimeUnavailable, Retryable: true})
	case errors.Is(err, ErrConflict):
		c.JSON(http.StatusConflict, httpx.ErrorResponse{Error: err.Error(), Code: "idempotency_conflict"})
	default:
		var de *Error
		if errors.As(err, &de) {
			c.JSON(statusForCode(de.Code), httpx.ErrorResponse{Error: de.Message, Code: de.Code, Retryable: de.Retryable})
			return
		}
		httpx.InternalError(c, err)
	}
}

func statusForCode(code string) int {
	switch code {
	case ErrCodeNotebookNotRunning, ErrCodeKernelUnavailable, ErrCodeKernelDied, ErrCodeRuntimeUnavailable:
		return http.StatusServiceUnavailable
	case ErrCodeExecutionTimeout:
		return http.StatusGatewayTimeout
	case ErrCodeExecutionCancelled, ErrCodeContentConflict, ErrCodeRecoveryUncertain, ErrCodeStatusConflict:
		return http.StatusConflict
	case ErrCodePathInvalid:
		return http.StatusBadRequest
	case ErrCodeOutputTooLarge:
		return http.StatusRequestEntityTooLarge
	case ErrCodeApprovalRequired, ErrCodeApprovalDenied:
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// --- Contents ----------------------------------------------------------

// ContentEntryResponse is one entry of a notebook server directory listing.
type ContentEntryResponse struct {
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	Type         string    `json:"type"` // directory | notebook | file
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified"`
}

// DocumentResponse is a notebook document and the hash a later write must
// name as its base.
type DocumentResponse struct {
	Content     *jupyter.Notebook `json:"content"`
	ContentHash string            `json:"content_hash"`
}

// PutDocumentRequest is the body of PUT /notebooks/{name}/documents:
// the full .ipynb document and, optionally, the hash the caller last read.
type PutDocumentRequest struct {
	BaseHash string          `json:"base_hash"`
	Content  json.RawMessage `json:"content"`
}

// ExecutionPolicy is the project's notebook_execution.mcp_policy: the body of
// GET and PUT /notebook-execution-policy.
type ExecutionPolicy struct {
	MCPPolicy string `json:"mcp_policy"`
}

func (h *Handler) listContents(c *gin.Context) {
	entries, err := h.svc.ListContents(c.Request.Context(), currentProjectID(c), c.Param("name"), c.Query("path"))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	out := make([]ContentEntryResponse, 0, len(entries))
	for _, e := range entries {
		out = append(out, ContentEntryResponse{Name: e.Name, Path: e.Path, Type: e.Type, Size: e.Size, LastModified: e.LastModified})
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) getDocument(c *gin.Context) {
	doc, hash, err := h.svc.ReadDocument(c.Request.Context(), currentProjectID(c), c.Param("name"), c.Query("path"))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, DocumentResponse{Content: doc, ContentHash: hash})
}

func (h *Handler) putDocument(c *gin.Context) {
	var body PutDocumentRequest
	if !httpx.BindJSON(c, &body) {
		return
	}
	doc, err := jupyter.ParseNotebook(body.Content)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid notebook content: "+err.Error())
		return
	}
	if err := h.svc.WriteDocument(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), c.Query("path"), doc, body.BaseHash); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// --- Kernel sessions -----------------------------------------------------

func (h *Handler) createKernelSession(c *gin.Context) {
	var body CreateKernelSessionRequest
	if !httpx.BindJSON(c, &body) {
		return
	}
	ks, err := h.svc.CreateKernelSession(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), body)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewKernelSessionResponse(ks))
}

func (h *Handler) listKernelSessions(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	list, err := h.svc.ListKernelSessions(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), limit, offset)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewKernelSessionResponses(list))
}

func (h *Handler) getKernelSession(c *gin.Context) {
	ks, err := h.svc.GetKernelSessionForActor(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), c.Param("id"))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewKernelSessionResponse(ks))
}

func (h *Handler) interruptKernelSession(c *gin.Context) {
	if err := h.svc.InterruptKernelSession(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), c.Param("id")); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) restartKernelSession(c *gin.Context) {
	if err := h.svc.RestartKernelSession(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), c.Param("id")); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) closeKernelSession(c *gin.Context) {
	if err := h.svc.CloseKernelSession(c.Request.Context(), actorFrom(c), currentProjectID(c), c.Param("name"), c.Param("id")); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// --- Executions ----------------------------------------------------------

func (h *Handler) listProjectExecutions(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	list, total, err := h.svc.ListExecutions(c.Request.Context(), currentProjectID(c), strings.TrimSpace(c.Query("notebook")), limit, offset)
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	if limit > 0 {
		httpx.SetTotalCountHeader(c, limit, total)
	}
	c.JSON(http.StatusOK, NewNotebookExecutionResponses(list))
}

func (h *Handler) getExecution(c *gin.Context) {
	exec, err := h.svc.GetExecution(c.Request.Context(), currentProjectID(c), c.Param("id"))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewNotebookExecutionResponse(exec))
}

func (h *Handler) getExecutionCode(c *gin.Context) {
	code, err := h.svc.ExecutionCode(c.Request.Context(), currentProjectID(c), c.Param("id"))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewExecutionCodeResponse(code))
}

func (h *Handler) cancelExecution(c *gin.Context) {
	notebookName, ok := h.executionNotebook(c)
	if !ok {
		return
	}
	if err := h.svc.CancelExecution(c.Request.Context(), actorFrom(c), currentProjectID(c), notebookName, c.Param("id")); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) approveExecution(c *gin.Context) {
	notebookName, ok := h.executionNotebook(c)
	if !ok {
		return
	}
	if err := h.svc.ApproveExecution(c.Request.Context(), actorFrom(c), currentProjectID(c), notebookName, c.Param("id")); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) denyExecution(c *gin.Context) {
	notebookName, ok := h.executionNotebook(c)
	if !ok {
		return
	}
	if err := h.svc.DenyExecution(c.Request.Context(), actorFrom(c), currentProjectID(c), notebookName, c.Param("id")); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// executionNotebook resolves the notebook an id-addressed execution belongs
// to, for the Service methods that verify the (notebook, execution) pair.
func (h *Handler) executionNotebook(c *gin.Context) (string, bool) {
	exec, err := h.svc.GetExecution(c.Request.Context(), currentProjectID(c), c.Param("id"))
	if err != nil {
		writeExecutionError(c, err)
		return "", false
	}
	return exec.NotebookName, true
}

// --- Policy ---------------------------------------------------------------

func (h *Handler) getPolicy(c *gin.Context) {
	policy, err := h.svc.GetPolicy(c.Request.Context(), currentProjectID(c))
	if err != nil {
		writeExecutionError(c, err)
		return
	}
	c.JSON(http.StatusOK, ExecutionPolicy{MCPPolicy: policy})
}

func (h *Handler) setPolicy(c *gin.Context) {
	var body ExecutionPolicy
	if !httpx.BindJSON(c, &body) {
		return
	}
	if err := h.svc.SetPolicy(c.Request.Context(), actorFrom(c), currentProjectID(c), body.MCPPolicy); err != nil {
		writeExecutionError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
