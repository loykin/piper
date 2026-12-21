package security

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
)

// RespondUnauthorized writes a 401 response for a request that carries no
// valid identity at all, and aborts the gin context. msg defaults to
// "authentication required" when empty.
//
// Callers must pick 401 vs. 403 based on whether an identity was resolved,
// never on the outcome of a role/permission check — conflating the two hides
// "you're not logged in" behind "forbidden", which silently defeats a
// frontend's 401-triggered re-authentication flow.
func RespondUnauthorized(c *gin.Context, msg string) {
	if msg == "" {
		msg = "authentication required"
	}
	httpx.AbortError(c, http.StatusUnauthorized, msg)
}

// RespondForbidden writes a 403 response for a caller with a resolved
// identity that lacks the required role/permission, and aborts the gin
// context.
func RespondForbidden(c *gin.Context, msg string) {
	httpx.AbortError(c, http.StatusForbidden, msg)
}
