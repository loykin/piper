package execplane

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
)

// newMemberSystemRouter is the Member's system router: the settings of this
// execution plane (runtime, artifact store) and the credentials of its
// reserved system project, under /system. Only the Member endpoint reaches
// it, for a system delegation (empty project id, admin role), which the
// Home issues only behind its system-admin check and relays from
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
func (p *App) registerSystemRoutes(system *gin.RouterGroup) {
	system.GET("/settings", func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Settings())
	})
	// GET /storage/settings is a read-only diagnostic: the artifact storage
	// backend (bucket/endpoint/region/which-backend) is deploy-time-only
	// configuration, the same class of setting as runtime.type or the
	// database driver — see storage_admin.go's StorageSettingsView doc
	// comment for the full rationale. There is deliberately no PUT;
	// changing the backend requires editing the Member's storage: block and
	// restarting it.
	system.GET("/storage/settings", func(c *gin.Context) {
		view, err := p.StorageSettings()
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		c.JSON(http.StatusOK, view)
	})
	// POST /storage/settings/test never persists anything or touches the
	// running store — it only opens a throwaway client against the given
	// candidate config to confirm it's reachable. It stays as an ops/API
	// tool for validating a storage: config edit before applying it.
	system.POST("/storage/settings/test", func(c *gin.Context) {
		var cfg StorageTestRequest
		if !httpx.BindJSON(c, &cfg) {
			return
		}
		c.JSON(http.StatusOK, p.TestStorageSettings(c.Request.Context(), cfg))
	})
}
