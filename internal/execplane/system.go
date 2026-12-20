package execplane

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
)

// newMemberSystemRouter is the Member's system router: the settings and
// backends of this execution plane and the credentials of its reserved
// system project, under /system. Only the Member endpoint reaches it, for a
// system delegation (empty project id, admin role), which the Home issues
// only behind its system-admin check and relays from
// /api/system/federation/members/{member}/… (member.ServeProjectHTTP;
// docs/design/control-execution-split.md §7). Like the project router it
// has no user authentication and is never mounted on a listener.
func (p *App) newMemberSystemRouter() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), httpx.LimitRequestBody(httpx.MaxRequestBodyBytes, nil))
	system := r.Group("/system", project.SystemContext())
	p.registerSystemRoutes(system)
	credential.NewHandler(p.credentials).RegisterRoutes(system)
	return r
}

// registerSystemRoutes registers this execution plane's settings routes.
// The backends are deploy-time configuration (the Member's storage: and
// stats: blocks, applied on restart), so /backends is read-only.
func (p *App) registerSystemRoutes(system *gin.RouterGroup) {
	system.GET("/settings", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Settings())
	})
	system.GET("/backends", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Backends(c.Request.Context()))
	})
}
