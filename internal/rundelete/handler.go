package rundelete

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// PutRequest is the body of PUT /retention: both periods as they shall be.
type PutRequest struct {
	FilesDays *int `json:"files_days"`
	RunDays   *int `json:"run_days"`
}

// RegisterRoutes mounts /retention of a project.
func (d *Deleter) RegisterRoutes(routes project.RoleRoutes) {
	routes.Viewer.GET("/retention", d.get)
	routes.Viewer.GET("/retention/preview", d.preview)
	routes.Admin.PUT("/retention", d.put)
}

func currentProject(c *gin.Context) string {
	pctx, _ := project.FromContext(c.Request.Context())
	return pctx.ID
}

func (d *Deleter) get(c *gin.Context) {
	out, err := d.Get(c.Request.Context(), currentProject(c))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (d *Deleter) put(c *gin.Context) {
	var req PutRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	now := time.Now().UTC()
	s := Setting{FilesDays: req.FilesDays, RunDays: req.RunDays, UpdatedAt: &now}
	if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
		s.UpdatedBy = identity.ID
	}
	if err := d.Set(c.Request.Context(), currentProject(c), s); err != nil {
		writeError(c, err)
		return
	}
	d.get(c)
}

// preview answers for the periods in the query, one that is absent follows the
// installation.
func (d *Deleter) preview(c *gin.Context) {
	var s Setting
	for name, into := range map[string]**int{"files_days": &s.FilesDays, "run_days": &s.RunDays} {
		text := c.Query(name)
		if text == "" {
			continue
		}
		days, err := strconv.Atoi(text)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, name+" must be a number of days")
			return
		}
		*into = &days
	}
	out, err := d.Preview(c.Request.Context(), currentProject(c), s, time.Now())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func writeError(c *gin.Context, err error) {
	if errors.Is(err, ErrInvalid) {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	httpx.InternalError(c, err)
}
