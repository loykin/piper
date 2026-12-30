package controlplane

import (
	"net/http"

	"github.com/gin-gonic/gin"

	authpkg "github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// CapabilitiesResponse is the body of GET /api/capabilities: which optional
// access-control capabilities this server has.
type CapabilitiesResponse struct {
	Authentication bool   `json:"authentication"`
	LoginRoutes    bool   `json:"login_routes"`
	LoginMode      string `json:"login_mode"`
	LoginURL       string `json:"login_url"`
	// SignUp reports whether people can ask for an account themselves
	// (POST /api/auth/signup).
	SignUp                  bool `json:"sign_up"`
	UserDirectory           bool `json:"user_directory"`
	UserManagement          bool `json:"user_management"`
	ProjectMemberManagement bool `json:"project_member_management"`
	// AgentTokens reports whether users can create agent tokens for the
	// MCP endpoint.
	AgentTokens bool `json:"agent_tokens"`
	// Federation reports whether the Home serves its federation directory.
	Federation bool `json:"federation"`
}

// registerAuthRoutes registers /api/capabilities and the optional
// access-control routes. federation reports whether the Home serves its
// federation directory routes.
func (p *App) registerAuthRoutes(r *gin.Engine, userAPI *gin.RouterGroup, federation bool) {
	loginMode := LoginModeNone
	loginURL := ""
	signUp := false
	if routes := p.cfg.Auth.LoginRoutes; routes != nil {
		loginMode = routes.LoginMode()
		loginURL = routes.LoginURL()
		signUp = routes.SignUp()
	}
	r.GET("/api/capabilities", func(c *gin.Context) {
		c.JSON(http.StatusOK, CapabilitiesResponse{
			Authentication:          !p.cfg.Auth.Trusted,
			LoginRoutes:             p.cfg.Auth.LoginRoutes != nil,
			LoginMode:               loginMode,
			LoginURL:                loginURL,
			SignUp:                  signUp,
			UserDirectory:           p.cfg.Auth.UserDirectory != nil,
			UserManagement:          p.cfg.Auth.UserManager != nil,
			ProjectMemberManagement: p.cfg.Auth.ProjectMemberManager != nil,
			AgentTokens:             p.cfg.Auth.AgentTokenManager != nil,
			Federation:              federation,
		})
	})
	if routes := p.cfg.Auth.LoginRoutes; routes != nil {
		routes.RegisterPublicRoutes(r.Group("/api"))
		routes.RegisterAuthenticatedRoutes(userAPI)
	}
	if directory := p.cfg.Auth.UserDirectory; directory != nil {
		memberships, _ := p.cfg.Auth.ProjectMemberManager.(security.UserMembershipDirectory)
		userHandler := authpkg.NewUserHandler(directory, p.cfg.Auth.UserManager, memberships)
		userHandler.RegisterRoutes(userAPI.Group("/system", security.RequireSystemAdmin(p.cfg.Auth.Authorizer)))
		userHandler.RegisterBootstrapRoutes(r.Group("/api"))
	}
	projectRoutes := func() *gin.RouterGroup {
		return userAPI.Group("/projects/:project_id", project.Require(p.repos.Directory, p.cfg.Auth.Authorizer, security.ProjectRoleViewer))
	}
	if members := p.cfg.Auth.ProjectMemberManager; members != nil {
		project.NewMemberHandler(members, p.cfg.Auth.UserDirectory).RegisterRoutes(projectRoutes())
	}
	if tokens := p.cfg.Auth.AgentTokenManager; tokens != nil {
		authpkg.NewAgentTokenHandler(tokens, p.cfg.Auth.UserDirectory).RegisterRoutes(projectRoutes())
	}
}
