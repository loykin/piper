package controlplane

import (
	"net/http"

	"github.com/gin-gonic/gin"

	authpkg "github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// registerAuthRoutes registers /api/capabilities and the optional
// access-control routes. federation reports whether the Home serves its
// federation directory routes.
func (p *App) registerAuthRoutes(r *gin.Engine, userAPI *gin.RouterGroup, federation bool) {
	loginMode := ""
	loginURL := ""
	if routes := p.cfg.Auth.LoginRoutes; routes != nil {
		loginMode = routes.LoginMode()
		loginURL = routes.LoginURL()
	}
	r.GET("/api/capabilities", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"authentication":            !p.cfg.Auth.Trusted,
			"login_routes":              p.cfg.Auth.LoginRoutes != nil,
			"login_mode":                loginMode,
			"login_url":                 loginURL,
			"user_directory":            p.cfg.Auth.UserDirectory != nil,
			"user_management":           p.cfg.Auth.UserManager != nil,
			"project_member_management": p.cfg.Auth.ProjectMemberManager != nil,
			"federation":                federation,
		})
	})
	if routes := p.cfg.Auth.LoginRoutes; routes != nil {
		routes.RegisterPublicRoutes(r.Group("/api"))
		routes.RegisterAuthenticatedRoutes(userAPI)
	}
	if directory := p.cfg.Auth.UserDirectory; directory != nil {
		memberships, _ := p.cfg.Auth.ProjectMemberManager.(security.UserMembershipDirectory)
		userHandler := authpkg.NewUserHandler(directory, p.cfg.Auth.UserManager, memberships)
		userHandler.RegisterRoutes(userAPI.Group("/system", p.requireSystemAdmin()))
		userHandler.RegisterBootstrapRoutes(r.Group("/api"))
	}
	if members := p.cfg.Auth.ProjectMemberManager; members != nil {
		project.NewMemberHandler(members, p.cfg.Auth.UserDirectory).RegisterRoutes(userAPI.Group(
			"/projects/:project_id",
			project.Require(p.repos.Directory, p.cfg.Auth.Authorizer, security.ProjectRoleViewer),
		))
	}
}
