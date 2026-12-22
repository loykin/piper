package project

import (
	"context"
	"net/http"

	"github.com/loykin/piper/internal/httpx"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/security"
)

// Context carries the resolved project and the caller's role within it.
type Context struct {
	ID            string
	OwnerMemberID string
	Role          security.ProjectRole
}

type contextKey struct{}

func WithContext(ctx context.Context, project Context) context.Context {
	return context.WithValue(ctx, contextKey{}, project)
}

func FromContext(ctx context.Context) (Context, bool) {
	project, ok := ctx.Value(contextKey{}).(Context)
	return project, ok
}

// RequireRole returns a Gin middleware that checks the caller's role in the
// current project context (set by a prior Require call).
// Used to enforce member/admin requirements on individual routes.
func RequireRole(minRole security.ProjectRole) gin.HandlerFunc {
	return func(c *gin.Context) {
		projectContext, ok := FromContext(c.Request.Context())
		if !ok {
			httpx.Error(c, http.StatusInternalServerError, "project context missing")
			c.Abort()
			return
		}
		if projectContext.Role < minRole {
			security.RespondForbidden(c, "insufficient project role")
			return
		}
		c.Next()
	}
}

// Require is a Gin middleware that resolves :project_id from the URL with
// Authorize and continues only when the caller may use the project.
func Require(repo Repository, authorizer security.Authorizer, minRole security.ProjectRole) gin.HandlerFunc {
	return func(c *gin.Context) {
		if Authorize(c, repo, authorizer, c.Param("project_id"), minRole) {
			c.Next()
		}
	}
}

// Authorize resolves projectID from the directory and the caller's role in
// it, and stores the resulting Context (ID, owner, role) in c's request
// context. It reports false after answering 404 (no such project), 401 (no
// identity), 403 (no access, or a role below minRole) or 500 (the role could
// not be read). When authorizer is nil (trusted
// mode) every caller is treated as ProjectRoleAdmin. Require and the
// Home's project relay share it, so both resolve a project the same way.
func Authorize(c *gin.Context, repo Repository, authorizer security.Authorizer, projectID string, minRole security.ProjectRole) bool {
	p, err := repo.Get(c.Request.Context(), projectID)
	if err != nil {
		httpx.InternalError(c, err)
		c.Abort()
		return false
	}
	if p == nil {
		httpx.Error(c, http.StatusNotFound, "project not found")
		c.Abort()
		return false
	}

	// Default to the minimum requested role; trusted mode elevates to Admin.
	role := minRole
	if authorizer == nil {
		role = security.ProjectRoleAdmin // trusted mode: full access
	} else {
		identity, _ := security.IdentityFromContext(c.Request.Context())
		if identity == nil {
			security.RespondUnauthorized(c, "")
			return false
		}
		resolvedRole, err := authorizer.ProjectRole(c.Request.Context(), identity, projectID)
		if err != nil {
			security.RespondAuthorizationError(c, err)
			return false
		}
		if resolvedRole < minRole {
			security.RespondForbidden(c, "insufficient project role")
			return false
		}
		role = resolvedRole
	}

	ctx := WithContext(c.Request.Context(), Context{ID: p.ID, OwnerMemberID: p.OwnerMemberID, Role: role})
	c.Request = c.Request.WithContext(ctx)
	return true
}

// RequireTrusted resolves the project for an already-authenticated
// infrastructure caller. It performs no user membership lookup.
func RequireTrusted(repo Repository) gin.HandlerFunc {
	return Require(repo, nil, security.ProjectRoleAdmin)
}

// SystemContext injects the reserved system project into the request context
// with admin role, so project-scoped handlers can serve system-scoped
// resources. Callers MUST gate this behind a system-admin authorization check.
func SystemContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := WithContext(c.Request.Context(), Context{ID: SystemID, Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
