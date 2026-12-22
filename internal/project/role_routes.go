package project

import (
	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/security"
)

// RoleRoutes are the router groups a project handler registers its routes
// on, one per minimum role. A handler picks a group; it never checks the
// route's role itself.
type RoleRoutes struct {
	Viewer *gin.RouterGroup
	Member *gin.RouterGroup
	Admin  *gin.RouterGroup
}

// NewRoleRoutes composes the role groups under rg. Each checks its role
// first and runs then only for a caller who has it.
func NewRoleRoutes(rg *gin.RouterGroup, then ...gin.HandlerFunc) RoleRoutes {
	group := func(role security.ProjectRole) *gin.RouterGroup {
		return rg.Group("", append(gin.HandlersChain{RequireRole(role)}, then...)...)
	}
	return RoleRoutes{
		Viewer: group(security.ProjectRoleViewer),
		Member: group(security.ProjectRoleMember),
		Admin:  group(security.ProjectRoleAdmin),
	}
}
