// Package security defines authentication and authorization capabilities.
package security

import (
	"context"
	"fmt"
	"net/http"
)

// Identity represents an authenticated caller.
type Identity struct {
	ID          string
	DisplayName string
	Username    string
	SystemAdmin bool
	// MustChangePassword: the identity may only change its password and
	// sign out (the control plane's authenticateUser refuses the rest).
	MustChangePassword bool
	// ProjectScope, when set, limits the identity to one project and a
	// role ceiling (an agent token). The Authorizer applies it.
	ProjectScope *ProjectScope
}

// ProjectRole is the access level a caller holds within a project.
type ProjectRole int

const (
	ProjectRoleViewer ProjectRole = iota + 1
	ProjectRoleMember
	ProjectRoleAdmin
)

// String is the role's wire and storage name: viewer, member or admin.
func (r ProjectRole) String() string {
	switch r {
	case ProjectRoleViewer:
		return "viewer"
	case ProjectRoleMember:
		return "member"
	case ProjectRoleAdmin:
		return "admin"
	default:
		return fmt.Sprintf("ProjectRole(%d)", int(r))
	}
}

// ProjectRoles lists every role, lowest first.
func ProjectRoles() []ProjectRole {
	return []ProjectRole{ProjectRoleViewer, ProjectRoleMember, ProjectRoleAdmin}
}

// ParseProjectRole is the inverse of String; any other value is an error.
func ParseProjectRole(s string) (ProjectRole, error) {
	for _, role := range ProjectRoles() {
		if s == role.String() {
			return role, nil
		}
	}
	return 0, fmt.Errorf("role must be viewer, member or admin, got %q", s)
}

// Authenticator establishes the identity associated with an HTTP request.
type Authenticator interface {
	// Authenticate extracts the caller's identity from the request.
	// Returns (nil, nil) for anonymous requests. A credential it does not
	// accept is a *RefusedError (401); any other error is an internal
	// failure (500).
	Authenticate(ctx context.Context, r *http.Request) (*Identity, error)
}

// Authorizer decides which system and project operations an identity may use.
// It denies access with a *RefusedError (403); any other error means the
// decision could not be made and is an internal failure (500).
type Authorizer interface {
	// ListProjectRoles returns the identity's project memberships, mapped
	// to their role. It does not expand a system admin to every project;
	// callers decide system-admin access with AuthorizeSystem. It refuses
	// nobody: no memberships is an empty map.
	ListProjectRoles(ctx context.Context, identity *Identity) (map[string]ProjectRole, error)

	// ProjectRole resolves the identity's role in projectID.
	// It refuses an identity that cannot access the project.
	// It is the one place an identity's ProjectScope applies: no access
	// outside the scope's project, and at most its MaxRole inside it.
	ProjectRole(ctx context.Context, identity *Identity, projectID string) (ProjectRole, error)

	// AuthorizeSystem returns nil for a system admin and refuses anyone
	// else.
	AuthorizeSystem(ctx context.Context, identity *Identity) error
}

// ── context helpers ──────────────────────────────────────────────────────────

type identityKey struct{}

// WithIdentity stores the authenticated identity in the context.
func WithIdentity(ctx context.Context, id *Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// IdentityFromContext retrieves the identity stored by the auth middleware.
// Returns (nil, false) in trusted/no-auth mode.
func IdentityFromContext(ctx context.Context) (*Identity, bool) {
	id, ok := ctx.Value(identityKey{}).(*Identity)
	return id, ok && id != nil
}
