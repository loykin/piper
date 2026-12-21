package mlflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/integration/outbox"
	"github.com/loykin/piper/internal/outbound"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// HandlerDeps wires the REST API (design doc section 11.1/11.2) to its
// collaborators. Only the Integrations CRUD/test endpoints and the run-link
// read endpoint are implemented in this phase — MLflowSyncJob (section
// 11.3) is out of scope, same as the reconciler it exists to drive.
type HandlerDeps struct {
	Repo        Repository
	Outbox      outbox.Repository
	Clients     ClientFactory
	Credentials interface {
		ValidateMlflowCredential(ctx context.Context, projectID, name string) error
	}
	// Runs looks up a run in its project; GET /runs/:id/mlflow-links
	// answers 404 for a run that is not in the request's project.
	Runs interface {
		Get(ctx context.Context, projectID, id string) (*run.Run, error)
	}
	DispatcherEnabled bool
	// Outbound is the installation's outbound policy; a TrackingURI the
	// server may not call is refused at create/update.
	Outbound outbound.Policy
	// GenID generates a new integration ID. Defaults to uuid.NewString.
	GenID func() string
}

type Handler struct {
	deps HandlerDeps
}

var errInvalidCredentialRef = errors.New("invalid credential reference")

func NewHandler(deps HandlerDeps) *Handler {
	if deps.GenID == nil {
		deps.GenID = uuid.NewString
	}
	return &Handler{deps: deps}
}

func (h *Handler) validateCredentialRef(ctx context.Context, projectID, ref string) error {
	if h.deps.Credentials == nil {
		return errors.New("credential store is unavailable")
	}
	err := h.deps.Credentials.ValidateMlflowCredential(ctx, projectID, strings.TrimSpace(ref))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, credential.ErrNotFound), errors.Is(err, credential.ErrDisabled), errors.Is(err, credential.ErrInvalid):
		return fmt.Errorf("%w: %s", errInvalidCredentialRef, err.Error())
	default:
		return err
	}
}

// checkTrackingURI checks the storage rule first, so a missing or malformed
// URI is reported as such, then whether the server may call it.
func (h *Handler) checkTrackingURI(raw string) error {
	if err := validateTrackingURI(raw); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := h.deps.Outbound.CheckURL(raw); err != nil {
		return fmt.Errorf("%w: tracking_uri: %v", ErrInvalid, err)
	}
	return nil
}

func writeCredentialRefError(c *gin.Context, err error) {
	if errors.Is(err, errInvalidCredentialRef) {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	httpx.InternalError(c, err, "failed to validate MLflow credential")
}

// RegisterRoutes mounts the Integrations CRUD/test endpoints and the
// run-link read endpoint on rg (a project-scoped router group — see
// member_project.go's registerMemberProjectRoutes for the composition
// pattern every other project-scoped domain handler in this codebase
// follows). Read endpoints require only viewer; write endpoints require
// admin (design doc section 11.1's role column).
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/mlflow-integrations", h.list)
	rg.GET("/mlflow-integrations/:id", h.get)
	rg.GET("/runs/:id/mlflow-links", h.runLinks)

	admin := rg.Group("", project.RequireRole(security.ProjectRoleAdmin))
	admin.POST("/mlflow-integrations", h.create)
	admin.PUT("/mlflow-integrations/:id", h.update)
	admin.DELETE("/mlflow-integrations/:id", h.delete)
	admin.POST("/mlflow-integrations/:id/test", h.test)
}

// IntegrationRequest is the shared create/update request body — every
// field MLflowIntegration exposes except identity/audit fields (ID,
// CreatedBy, CreatedAt, UpdatedAt, DeletedAt), which the server owns.
// CredentialRef only ever carries a *name* (internal/credential.Store resolves
// the actual secret separately), so this type — and MLflowIntegration
// itself — never has a credential value to leak in a response (design doc
// section 11.1: "list of connections, excluding credentials").
type IntegrationRequest struct {
	Name               string `json:"name"`
	TrackingURI        string `json:"tracking_uri"`
	CredentialRef      string `json:"credential_ref"`
	Enabled            bool   `json:"enabled"`
	Default            bool   `json:"default"`
	ExportPipelines    bool   `json:"export_pipelines"`
	ExperimentTemplate string `json:"experiment_template"`
	ArtifactMode       string `json:"artifact_mode"`
}

func (h *Handler) list(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	limit, offset := httpx.ParseLimitOffset(c)
	items, err := h.deps.Repo.ListIntegrations(c.Request.Context(), projectContext.ID, limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.deps.Repo.CountIntegrations(c.Request.Context(), projectContext.ID)
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	backlogs := map[string]outbox.Backlog{}
	if h.deps.Outbox != nil && len(items) > 0 {
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.ID
		}
		if b, err := h.deps.Outbox.Backlog(c.Request.Context(), ids); err == nil {
			backlogs = b
		}
	}
	details := make([]IntegrationDetailResponse, 0, len(items))
	for _, item := range items {
		details = append(details, h.integrationDetailFromBacklog(item, backlogs[item.ID]))
	}
	c.JSON(http.StatusOK, details)
}

// IntegrationResponse is the API shape of an MLflow integration, built
// only by NewIntegrationResponse; handlers never serialize
// MLflowIntegration itself. CredentialRef is a credential's name, never its
// value.
type IntegrationResponse struct {
	ID                 string    `json:"id"`
	ProjectID          string    `json:"project_id"`
	Name               string    `json:"name"`
	TrackingURI        string    `json:"tracking_uri"`
	CredentialRef      string    `json:"credential_ref"`
	Enabled            bool      `json:"enabled"`
	Default            bool      `json:"default"`
	ExportPipelines    bool      `json:"export_pipelines"`
	ExperimentTemplate string    `json:"experiment_template"`
	ArtifactMode       string    `json:"artifact_mode"`
	CreatedBy          string    `json:"created_by,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// NewIntegrationResponse builds the API shape of m.
func NewIntegrationResponse(m *MLflowIntegration) IntegrationResponse {
	return IntegrationResponse{
		ID:                 m.ID,
		ProjectID:          m.ProjectID,
		Name:               m.Name,
		TrackingURI:        m.TrackingURI,
		CredentialRef:      m.CredentialRef,
		Enabled:            m.Enabled,
		Default:            m.Default,
		ExportPipelines:    m.ExportPipelines,
		ExperimentTemplate: m.ExperimentTemplate,
		ArtifactMode:       m.ArtifactMode,
		CreatedBy:          m.CreatedBy,
		CreatedAt:          m.CreatedAt,
		UpdatedAt:          m.UpdatedAt,
	}
}

// Health values of IntegrationDetailResponse: disabled when the dispatcher
// or the integration is off, degraded when it has dead events.
const (
	HealthHealthy  = "healthy"
	HealthDegraded = "degraded"
	HealthDisabled = "disabled"
)

// IntegrationDetailResponse is the list and GET-by-id shape: the
// integration plus a small health/backlog snapshot (design doc section
// 11.1: "connection/health/backlog").
type IntegrationDetailResponse struct {
	IntegrationResponse
	SystemEnabled       bool    `json:"system_enabled"`
	Health              string  `json:"health"` // HealthHealthy, HealthDegraded or HealthDisabled
	PendingEvents       int     `json:"pending_events"`
	DeadEvents          int     `json:"dead_events"`
	OldestPendingAgeSec float64 `json:"oldest_pending_age_seconds,omitempty"`
}

// integrationDetail builds the single-item detail view, fetching item's own
// backlog in one round trip. list() instead fetches every row's backlog in
// one batched call (Outbox.Backlog) and calls integrationDetailFromBacklog
// directly, since looping this method per row would reintroduce the same
// per-row query fan-out Backlog exists to avoid.
func (h *Handler) integrationDetail(ctx context.Context, item *MLflowIntegration) IntegrationDetailResponse {
	backlog := outbox.Backlog{}
	if h.deps.Outbox != nil {
		if b, err := h.deps.Outbox.Backlog(ctx, []string{item.ID}); err == nil {
			backlog = b[item.ID]
		}
	}
	return h.integrationDetailFromBacklog(item, backlog)
}

func (h *Handler) integrationDetailFromBacklog(item *MLflowIntegration, backlog outbox.Backlog) IntegrationDetailResponse {
	detail := IntegrationDetailResponse{
		IntegrationResponse: NewIntegrationResponse(item),
		SystemEnabled:       h.deps.DispatcherEnabled,
		Health:              HealthDisabled,
		PendingEvents:       backlog.Pending,
		DeadEvents:          backlog.Dead,
	}
	if backlog.OldestPending != nil {
		detail.OldestPendingAgeSec = time.Since(*backlog.OldestPending).Seconds()
	}
	if h.deps.DispatcherEnabled && item.Enabled {
		detail.Health = HealthHealthy
		if detail.DeadEvents > 0 {
			detail.Health = HealthDegraded
		}
	}
	return detail
}

func (h *Handler) get(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	item, err := h.deps.Repo.GetIntegration(c.Request.Context(), projectContext.ID, c.Param("id"))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if item == nil || item.IsDeleted() {
		httpx.Error(c, http.StatusNotFound, "mlflow integration not found")
		return
	}
	detail := h.integrationDetail(c.Request.Context(), item)
	c.JSON(http.StatusOK, detail)
}

func (h *Handler) create(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	var req IntegrationRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.checkTrackingURI(req.TrackingURI); err != nil {
		respondError(c, err)
		return
	}
	if err := h.validateCredentialRef(c.Request.Context(), projectContext.ID, req.CredentialRef); err != nil {
		writeCredentialRefError(c, err)
		return
	}
	m := &MLflowIntegration{
		ID:                 h.deps.GenID(),
		ProjectID:          projectContext.ID,
		Name:               strings.TrimSpace(req.Name),
		TrackingURI:        req.TrackingURI,
		CredentialRef:      strings.TrimSpace(req.CredentialRef),
		Enabled:            req.Enabled,
		Default:            req.Default,
		ExportPipelines:    req.ExportPipelines,
		ExperimentTemplate: req.ExperimentTemplate,
		ArtifactMode:       req.ArtifactMode,
	}
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok {
		m.CreatedBy = identity.ID
	}
	if m.ArtifactMode == "" {
		m.ArtifactMode = string(ArtifactModeReference)
	}
	if err := h.deps.Repo.CreateIntegration(c.Request.Context(), m); err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewIntegrationResponse(m))
}

func (h *Handler) update(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	id := c.Param("id")
	existing, err := h.deps.Repo.GetIntegration(c.Request.Context(), projectContext.ID, id)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if existing == nil || existing.IsDeleted() {
		httpx.Error(c, http.StatusNotFound, "mlflow integration not found")
		return
	}
	var req IntegrationRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.checkTrackingURI(req.TrackingURI); err != nil {
		respondError(c, err)
		return
	}
	if err := h.validateCredentialRef(c.Request.Context(), projectContext.ID, req.CredentialRef); err != nil {
		writeCredentialRefError(c, err)
		return
	}
	updated := &MLflowIntegration{
		ID:                 id,
		ProjectID:          projectContext.ID,
		Name:               strings.TrimSpace(req.Name),
		TrackingURI:        req.TrackingURI,
		CredentialRef:      strings.TrimSpace(req.CredentialRef),
		Enabled:            req.Enabled,
		Default:            req.Default,
		ExportPipelines:    req.ExportPipelines,
		ExperimentTemplate: req.ExperimentTemplate,
		ArtifactMode:       req.ArtifactMode,
		CreatedBy:          existing.CreatedBy,
	}
	if updated.ArtifactMode == "" {
		updated.ArtifactMode = string(ArtifactModeReference)
	}
	if err := h.deps.Repo.UpdateIntegration(c.Request.Context(), updated); err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewIntegrationResponse(updated))
}

// delete implements design doc section 11.1's deletion semantics exactly:
// stop the dispatcher (by soft-deleting the integration — Exporter.Handle
// treats a missing/disabled/deleted integration as "park, don't process"),
// preserve pending outbox events as `disabled` rather than losing them, and
// never touch the remote MLflow experiment/run or the mapping tables.
func (h *Handler) delete(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	id := c.Param("id")
	if err := h.deps.Repo.DeleteIntegration(c.Request.Context(), projectContext.ID, id); err != nil {
		respondError(c, err)
		return
	}
	if h.deps.Outbox != nil {
		if _, err := h.deps.Outbox.DisableIntegrationEvents(c.Request.Context(), id); err != nil {
			// The integration is already soft-deleted at this point — a
			// failure here just means some pending events stay `pending`
			// instead of `disabled`, which the Exporter's own
			// integration-deleted check (Handle, exporter.go) still parks
			// safely on its own. Not worth failing the whole delete over.
			slog.Warn("mlflow: failed disabling outbox events for deleted integration", "integration_id", id, "err", err)
		}
	}
	c.Status(http.StatusNoContent)
}

type ConnectionTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// test implements design doc section 5.3's connection test: a single
// bounded experiment lookup, never a mutating create, with only a
// redacted success/failure message persisted or returned — never a raw
// remote response body or credential.
func (h *Handler) test(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	integration, err := h.deps.Repo.GetIntegration(c.Request.Context(), projectContext.ID, c.Param("id"))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if integration == nil || integration.IsDeleted() {
		httpx.Error(c, http.StatusNotFound, "mlflow integration not found")
		return
	}
	client, err := h.deps.Clients(c.Request.Context(), integration)
	if err != nil {
		c.JSON(http.StatusOK, ConnectionTestResult{OK: false, Message: redactErr(err)})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	// A GetExperimentByName probe never creates or mutates anything —
	// whether the probe name resolves to a real experiment or not, a clean
	// (possibly not-found) response proves connectivity + auth work.
	if _, err := client.GetExperimentByName(ctx, "__piper_connection_test__"); err != nil {
		c.JSON(http.StatusOK, ConnectionTestResult{OK: false, Message: redactErr(err)})
		return
	}
	c.JSON(http.StatusOK, ConnectionTestResult{OK: true, Message: "connected"})
}

// RunLinkView is the safe, credential-free projection of MLflowRunLink
// returned by GET /runs/{id}/mlflow-links (design doc section 11.2:
// "never return MLflow API credentials or raw artifact URIs" — this type
// already has neither).
type RunLinkView struct {
	IntegrationID    string     `json:"integration_id"`
	MLflowRunID      string     `json:"mlflow_run_id,omitempty"`
	MLflowRunURL     string     `json:"mlflow_run_url,omitempty"`
	SyncStatus       string     `json:"sync_status"`
	LastErrorCode    string     `json:"last_error_code,omitempty"`
	LastErrorMessage string     `json:"last_error_message,omitempty"`
	LastSyncedAt     *time.Time `json:"last_synced_at,omitempty"`
}

// runLinks returns every MLflowRunLink for run :id — in practice at most
// one, since v1 allows only a single Default=true integration per project
// (design doc section 5.1), but this returns a list for forward
// compatibility with a future multi-integration fan-out.
func (h *Handler) runLinks(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	runID := c.Param("id")
	r, err := h.deps.Runs.Get(c.Request.Context(), projectContext.ID, runID)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if r == nil {
		httpx.Error(c, http.StatusNotFound, "run not found")
		return
	}
	integrations, err := h.deps.Repo.ListIntegrations(c.Request.Context(), projectContext.ID, 0, 0)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	views := make([]RunLinkView, 0, len(integrations))
	for _, integration := range integrations {
		link, err := h.deps.Repo.GetRunLink(c.Request.Context(), integration.ID, projectContext.ID, string(SourceTypePipeline), runID)
		if err != nil || link == nil {
			continue
		}
		views = append(views, RunLinkView{
			IntegrationID:    link.IntegrationID,
			MLflowRunID:      link.MLflowRunID,
			MLflowRunURL:     link.MLflowRunURL,
			SyncStatus:       link.SyncStatus,
			LastErrorCode:    link.LastErrorCode,
			LastErrorMessage: link.LastErrorMessage,
			LastSyncedAt:     link.LastSyncedAt,
		})
	}
	c.JSON(http.StatusOK, views)
}

func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrAlreadyExists):
		httpx.Error(c, http.StatusConflict, err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}
