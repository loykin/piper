// Package memberclient is the Home-to-Member contract for project lifecycle
// (docs/architecture/components.md#contract-member-rpc): CreateProject and
// DeleteProject, and the per-call delegation the Home signs and the Member
// verifies. Every other project request reaches the Member as HTTP over the
// project relay (internal/projectclient), not as a typed call.
package memberclient

import (
	"context"
	"errors"
	"time"

	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// ErrMemberUnavailable marks transport/routing failures where the owning
// Member cannot currently serve a project. HTTP callers should surface this
// as 503 rather than disguising it as a missing resource or a generic 500.
var ErrMemberUnavailable = errors.New("member unavailable")

// AuthContext is the authorization context Home resolves once (via its
// project-membership middleware) and hands to Member on every call, so
// Member never looks up membership itself. Every call, to a remote Member
// and to the in-process Local Member alike, binds the context to a short
// lifetime, operation, payload, and ProjectRef with an HMAC signature that
// the Member endpoint verifies (internal/membertunnel).
type AuthContext struct {
	ActorID     string
	Role        security.ProjectRole
	IssuedAt    time.Time
	ExpiresAt   time.Time
	Operation   string
	PayloadHash string
	// Nonce is random per delegation; the Member endpoint accepts each
	// nonce once within its lifetime.
	Nonce     string
	Signature string
}

// Client is the Home-to-Member project lifecycle contract. The Home reaches
// every Member, the Local Member included, through an internal/membertunnel
// transport (in-process or the gRPC tunnel), which signs each call; the
// Member's own implementation sits behind the membertunnel Endpoint that
// verifies it.
type Client interface {
	// CreateProject creates the owner's own projects row (the parent of every
	// project-owned row there) before the Home writes the directory entry. It
	// is idempotent: an existing row answers success and keeps its
	// created_at. An unreachable Member fails it and the Home answers 503
	// without writing the directory.
	CreateProject(ctx context.Context, auth AuthContext, ref project.ProjectRef) error
	// DeleteProject runs the full project delete on the Member that owns the
	// project: it stops the project's live workloads, purges its statistics,
	// removes its storage prefix and local directories, and deletes its own
	// projects row (whose ON DELETE CASCADE removes the project-owned rows).
	// The Home deletes its directory entry afterwards.
	DeleteProject(ctx context.Context, auth AuthContext, ref project.ProjectRef) error
}
