package controlplane

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/settings"
)

// Describe is what this Home was configured with and what its database and its
// retention jobs say. Its Members answer for themselves (relaySystem).
func (p *App) Describe(ctx context.Context) settings.Sheet {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := p.cfg.Settings.Clone()
	items, database := p.repos.Describe(ctx)
	out.Add(settings.Database, items...).Health = &database
	items, last := p.retention.Describe()
	out.Add(settings.OldData, items...).Health = &last
	return out
}

func (p *App) registerSettings(userAPI gin.IRoutes) {
	userAPI.GET("/system/settings", security.RequireSystemAdmin(p.cfg.Auth.Authorizer), func(c *gin.Context) {
		c.JSON(http.StatusOK, p.Describe(c.Request.Context()))
	})
}
