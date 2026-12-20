package project

import (
	"time"

	"github.com/loykin/piper/internal/security"
)

// The project directory's and memberships' HTTP request and response
// bodies. A response is built only by its constructor; handlers never
// serialize Project itself.

// Response is the API shape of a project directory entry, with the role
// the server enforces for the caller in it.
type Response struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	OwnerMemberID string    `json:"owner_member_id"`
	Role          string    `json:"role"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// NewResponse builds the API shape of p for a caller holding role in it.
func NewResponse(p *Project, role security.ProjectRole) Response {
	return Response{
		ID:            p.ID,
		Name:          p.Name,
		Description:   p.Description,
		OwnerMemberID: p.OwnerMemberID,
		Role:          role.String(),
		CreatedAt:     p.CreatedAt,
		UpdatedAt:     p.UpdatedAt,
	}
}

// CreateRequest is the body of POST /api/projects.
type CreateRequest struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	OwnerMemberID string `json:"owner_member_id"`
}

// MemberView is the API shape of a project membership.
type MemberView struct {
	ProjectID string `json:"project_id"`
	UserID    string `json:"user_id"`
	Username  string `json:"username,omitempty"`
	Role      string `json:"role"`
}

// MemberCandidate is a user who can be added to the project.
type MemberCandidate struct {
	Username string `json:"username"`
}

// AddMemberRequest is the body of POST /members; the user is named by
// username or user_id.
type AddMemberRequest struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// UpdateMemberRequest is the body of PATCH /members/{user_id}.
type UpdateMemberRequest struct {
	Role string `json:"role"`
}
