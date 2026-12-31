package execplane

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
)

// newMemberSystemRouter is the Member's system router: the settings of
// this execution plane and the credentials of its reserved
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
	credential.NewHandler(p.credentials).RegisterRoutes(project.NewRoleRoutes(system))
	return r
}

// registerSystemRoutes registers this execution plane's system routes.
// /settings is what its file says and how its parts are, to read. The few that
// forms decide by have a route of their own, for every member of a project
// (GET /system-settings on the project router).
func (p *App) registerSystemRoutes(system *gin.RouterGroup) {
	system.GET("/settings", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Describe(c.Request.Context()))
	})
}
