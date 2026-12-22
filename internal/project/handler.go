package project

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/loykin/piper/internal/httpx"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/statsstore"
)

var validProjectID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type Handler struct {
	repo         Repository
	authorizer   security.Authorizer
	owner        OwnerResolver
	creator      Creator
	beforeCreate BeforeCreate
	beforeDelete BeforeDelete
}

// OwnerResolver validates and resolves the Owner Member assigned when a Home
// creates a Project. requested is the optional owner_member_id from the API.
type OwnerResolver func(projectID, requested string) (string, error)

// Creator lets a Home persist a Project and its directory audit event in one
// transaction. Standalone handlers use Repository.Create directly.
type Creator func(ctx context.Context, value *Project, actorID string) error

// BeforeCreate creates the project's row on its owning Member
// (memberclient.Client.CreateProject) before the directory entry is written.
// A failure aborts the create with 503 and nothing is written.
type BeforeCreate func(ctx context.Context, value *Project) error

// BeforeDelete performs ownership-scoped cleanup that must succeed before
// project metadata is removed, such as purging statistics on the owning Member.
type BeforeDelete func(ctx context.Context, value *Project) error

// NewHandler creates a project Handler.
// authorizer may be nil only in trusted mode.
func NewHandler(repo Repository, authorizer security.Authorizer) *Handler {
	return NewHandlerWithOwner(repo, authorizer, nil)
}

func NewHandlerWithOwner(repo Repository, authorizer security.Authorizer, owner OwnerResolver) *Handler {
	return NewHandlerWithDirectory(repo, authorizer, owner, nil)
}

func NewHandlerWithDirectory(repo Repository, authorizer security.Authorizer, owner OwnerResolver, creator Creator) *Handler {
	if owner == nil {
		owner = func(_, requested string) (string, error) {
			if requested == "" || requested == LocalMemberID {
				return LocalMemberID, nil
			}
			return "", fmt.Errorf("remote Owner Member %q is not available in standalone mode", requested)
		}
	}
	return &Handler{repo: repo, authorizer: authorizer, owner: owner, creator: creator}
}

func (h *Handler) WithBeforeCreate(beforeCreate BeforeCreate) *Handler {
	h.beforeCreate = beforeCreate
	return h
}

func (h *Handler) WithBeforeDelete(beforeDelete BeforeDelete) *Handler {
	h.beforeDelete = beforeDelete
	return h
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	// List: any authenticated caller, filtered to the caller's projects.
	rg.GET("/projects", h.list)
	rg.GET("/projects/:project_id", Require(h.repo, h.authorizer, security.ProjectRoleViewer), h.get)
	admin := rg.Group("/", security.RequireSystemAdmin(h.authorizer))
	admin.POST("/projects", h.create)
	admin.DELETE("/projects/:project_id", h.delete)
}

// list answers the directory in its own order (oldest first) with the
// caller's role in each project: every project as admin for a system admin
// and in trusted mode, otherwise only the caller's memberships.
func (h *Handler) list(c *gin.Context) {
	ctx := c.Request.Context()
	roleOf := func(string) (security.ProjectRole, bool) { return security.ProjectRoleAdmin, true }
	var memberships map[string]security.ProjectRole
	if h.authorizer != nil {
		identity, _ := security.IdentityFromContext(ctx)
		if identity == nil {
			security.RespondUnauthorized(c, "")
			return
		}
		var err error
		if memberships, err = h.authorizer.ListProjectRoles(ctx, identity); err != nil {
			httpx.InternalError(c, err, "role lookup failed")
			return
		}
		// The Authorizer owns system-admin policy; do not infer it from identity fields.
		switch err := h.authorizer.AuthorizeSystem(ctx, identity); {
		case err == nil:
		case security.Refused(err):
			roleOf = func(projectID string) (security.ProjectRole, bool) {
				role, ok := memberships[projectID]
				return role, ok
			}
		default:
			security.RespondAuthorizationError(c, err)
			return
		}
	}

	projects, err := h.repo.List(ctx)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	out := make([]Response, 0, len(projects))
	for _, p := range visibleProjects(projects) {
		if role, ok := roleOf(p.ID); ok {
			out = append(out, NewResponse(p, role, memberships[p.ID]))
		}
	}
	c.JSON(http.StatusOK, out)
}

// visibleProjects drops reserved system projects from a listing.
func visibleProjects(projects []*Project) []*Project {
	out := make([]*Project, 0, len(projects))
	for _, p := range projects {
		if p == nil || Reserved(p.ID) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (h *Handler) create(c *gin.Context) {
	var req CreateRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if !validProjectID.MatchString(req.ID) {
		httpx.Error(c, http.StatusBadRequest, "id must contain only lowercase letters, numbers, and hyphens")
		return
	}
	if Reserved(req.ID) {
		httpx.Error(c, http.StatusBadRequest, "project id is reserved")
		return
	}
	if req.Name == "" {
		httpx.Error(c, http.StatusBadRequest, "name is required")
		return
	}
	ownerMemberID, err := h.owner(req.ID, strings.TrimSpace(req.OwnerMemberID))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	p := &Project{ID: req.ID, Name: req.Name, Description: strings.TrimSpace(req.Description), OwnerMemberID: ownerMemberID}
	existing, err := h.repo.Get(c.Request.Context(), p.ID)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if existing != nil {
		httpx.Error(c, http.StatusConflict, "project already exists")
		return
	}
	// The owner creates its own row first, so the directory never lists a
	// project its owner does not know (docs/design/control-execution-split.md §2).
	if h.beforeCreate != nil {
		if err := h.beforeCreate(c.Request.Context(), p); err != nil {
			httpx.Error(c, http.StatusServiceUnavailable, err.Error())
			return
		}
	}
	actorID := ""
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		actorID = identity.ID
	}
	create := h.repo.Create
	if h.creator != nil {
		create = func(ctx context.Context, value *Project) error { return h.creator(ctx, value, actorID) }
	}
	if err := create(c.Request.Context(), p); err != nil {
		httpx.Error(c, http.StatusConflict, err.Error())
		return
	}
	// Only a system admin (or trusted mode) creates projects: admin in each.
	membership, err := h.membershipRole(c, p.ID)
	if err != nil {
		httpx.InternalError(c, err, "role lookup failed")
		return
	}
	c.JSON(http.StatusCreated, NewResponse(p, security.ProjectRoleAdmin, membership))
}

// get answers the project resolved by Require, with the caller's role and
// membership role.
func (h *Handler) get(c *gin.Context) {
	projectContext, _ := FromContext(c.Request.Context())
	p, err := h.repo.Get(c.Request.Context(), projectContext.ID)
	if httpx.LookupFailed(c, err, p != nil, "project not found") {
		return
	}
	membership, err := h.membershipRole(c, p.ID)
	if err != nil {
		httpx.InternalError(c, err, "role lookup failed")
		return
	}
	c.JSON(http.StatusOK, NewResponse(p, projectContext.Role, membership))
}

// membershipRole is the caller's membership role in projectID, 0 when the
// caller is not a member, and always 0 in trusted mode (no identity, no
// memberships).
func (h *Handler) membershipRole(c *gin.Context, projectID string) (security.ProjectRole, error) {
	identity, _ := security.IdentityFromContext(c.Request.Context())
	if h.authorizer == nil || identity == nil {
		return 0, nil
	}
	memberships, err := h.authorizer.ListProjectRoles(c.Request.Context(), identity)
	return memberships[projectID], err
}

func (h *Handler) delete(c *gin.Context) {
	projectID := c.Param("project_id")
	if Reserved(projectID) {
		httpx.Error(c, http.StatusBadRequest, "project id is reserved")
		return
	}
	if projectID == DefaultID {
		httpx.Error(c, http.StatusBadRequest, "the default project cannot be deleted")
		return
	}
	p, err := h.repo.Get(c.Request.Context(), projectID)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if p == nil {
		httpx.Error(c, http.StatusNotFound, "project not found")
		return
	}
	projects, err := h.repo.List(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if len(visibleProjects(projects)) <= 1 {
		httpx.Error(c, http.StatusConflict, "the last project cannot be deleted")
		return
	}
	if h.beforeDelete != nil {
		if err := h.beforeDelete(c.Request.Context(), p); err != nil {
			message := err.Error()
			if errors.Is(err, statsstore.ErrBackendUnavailable) {
				message = "statistics backend unavailable"
			}
			httpx.Error(c, http.StatusServiceUnavailable, message)
			return
		}
	}
	if err := h.repo.Delete(c.Request.Context(), projectID); err != nil {
		httpx.Error(c, http.StatusConflict, err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
