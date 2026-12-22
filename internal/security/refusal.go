package security

import (
	"errors"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
)

// RefusedError is how an implementation of this package's interfaces says
// "no" to the caller: the credential is wrong, expired or revoked, the
// account is disabled, the project or operation is not theirs. Reason is
// shown to the caller.
//
// Every other error is an internal failure (a store that did not answer).
// Access is denied in both cases, but only a refusal says something about
// the caller: RespondAuthenticationError and RespondAuthorizationError
// answer it 401 or 403, and anything else 500.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// Refused reports whether err is, or wraps, a RefusedError.
func Refused(err error) bool {
	var refused *RefusedError
	return errors.As(err, &refused)
}

// RespondAuthenticationError answers an error of an authenticator or a
// sign-in: 401 with the reason of a refusal, else 500 with the cause only in
// the log. It aborts the gin context.
func RespondAuthenticationError(c *gin.Context, err error) {
	respondDenied(c, err, RespondUnauthorized)
}

// RespondAuthorizationError answers an error of an Authorizer: 403 with the
// reason of a refusal, else 500 with the cause only in the log. It aborts
// the gin context.
func RespondAuthorizationError(c *gin.Context, err error) {
	respondDenied(c, err, RespondForbidden)
}

func respondDenied(c *gin.Context, err error, refuse func(*gin.Context, string)) {
	var refused *RefusedError
	if errors.As(err, &refused) {
		refuse(c, refused.Reason)
		return
	}
	httpx.InternalError(c, err)
}
