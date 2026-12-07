// Package projectclient is the project API relay contract
// (docs/architecture/components.md#contract-member-project-relay): the Home
// relays every project request to the owning Member as one HTTP stream,
// and the Member's project router records mutations by Idempotency-Key
// (RecordMutations).
package projectclient

import (
	"context"
	"net/http"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
)

// StreamClient relays one project-scoped HTTP request. It preserves
// streaming bodies (uploads, artifact downloads, SSE) and WebSocket
// upgrades, and passes request headers such as Range through.
type StreamClient interface {
	ServeProjectHTTP(context.Context, memberclient.AuthContext, project.ProjectRef, http.ResponseWriter, *http.Request) error
}
