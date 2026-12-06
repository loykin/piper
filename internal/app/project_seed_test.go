package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/loykin/piper/pkg/project"
)

// seedProject creates a project owned by this bundled App's Local Member the
// way POST /projects does: the owner's own projects row first, then the
// directory entry (docs/design/control-execution-split.md §2).
func (p *App) seedProject(ctx context.Context, id string) error {
	if err := p.CreateProject(ctx, id); err != nil {
		return err
	}
	return p.control.Directory.Create(ctx, &project.Project{ID: id, Name: id, OwnerMemberID: project.LocalMemberID})
}

// postProject creates a project through the Home's project handler
// (POST /api/projects), which calls CreateProject on the owner before it
// writes the directory entry.
func postProject(router http.Handler, projectID, ownerMemberID string) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"id":%q,"name":%q,"owner_member_id":%q}`, projectID, projectID, ownerMemberID)
	req := httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
