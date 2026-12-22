package security

import "github.com/gin-gonic/gin"

// RequireSystemAdmin is the one guard for system-admin routes: 401 without
// an identity, 403 when authorizer.AuthorizeSystem refuses it. A nil
// authorizer (trusted mode) lets every caller through.
func RequireSystemAdmin(authorizer Authorizer) gin.HandlerFunc {
	return func(c *gin.Context) {
		if authorizer == nil {
			c.Next()
			return
		}
		identity, _ := IdentityFromContext(c.Request.Context())
		if identity == nil {
			RespondUnauthorized(c, "")
			return
		}
		if err := authorizer.AuthorizeSystem(c.Request.Context(), identity); err != nil {
			RespondAuthorizationError(c, err)
			return
		}
		c.Next()
	}
}
