package execplane

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
)

// The route tests of this package drive the execution plane the way users
// reach it: through a real Home (internal/controlplane) whose Local Member
// is the App under test, over the in-process transport and the Member
// endpoint. Only tests build the control plane here; the plane import rule
// (scripts/check-plane-imports.sh) checks non-test dependencies.

// testHome is the Home in front of one execution plane.
type testHome struct {
	control *controlplane.App
	// directory is a second handle on the Home's control database, for
	// assertions and for seeding entries the API cannot create (an owner
	// that is unreachable).
	directory project.Repository
	// db is that handle's database, for changing rows no API writes (a
	// user's disabled flag, a token's expiry).
	db    *sql.DB
	local *App
}

var testHomes sync.Map // *App → *testHome

// newTestHome builds a Home whose Local Member is local (nil: a Home
// without one) and seeds its default project, as the bundling root does.
// cfg.OutputDir is filled in; cfg.Auth zero means trusted mode.
func newTestHome(t *testing.T, local *App, cfg controlplane.Config) *testHome {
	t.Helper()
	cfg.OutputDir = t.TempDir()
	if !cfg.Auth.Trusted && cfg.Auth.Factory == nil && cfg.Auth.Authenticator == nil {
		cfg.Auth.Trusted = true
	}
	if local != nil && cfg.MetricsToken == "" {
		cfg.MetricsToken = local.cfg.Server.MetricsToken
	}
	control, err := controlplane.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	if local != nil {
		if err := control.EnsureDefaultProject(context.Background(), "", local.InProcess(project.LocalHomeID)); err != nil {
			t.Fatal(err)
		}
	}
	repos, err := controlstore.Open(store.DBConfig{Path: filepath.Join(cfg.OutputDir, "control.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	h := &testHome{control: control, directory: repos.Directory, db: repos.DB(), local: local}
	if local != nil {
		testHomes.Store(local, h)
	}
	return h
}

// homeOf returns the Home built in front of p by newTestPiper.
func homeOf(p *App) *testHome {
	h, ok := testHomes.Load(p)
	if !ok {
		panic("execplane test: no Home in front of this App; build it with newTestPiper or newTestHome")
	}
	return h.(*testHome)
}

// router is the Home's router with routing; its Local Member, when the Home
// has one, is reached over a fresh in-process transport for routing.HomeID.
func (h *testHome) router(extra http.Handler, routing controlplane.Routing) http.Handler {
	if routing.Local == nil && h.local != nil {
		homeID := routing.HomeID
		if homeID == "" {
			homeID = project.LocalHomeID
		}
		routing.Local = h.local.InProcess(homeID)
	}
	return h.control.Handler(extra, routing)
}

// Handler is the Home's router in front of p, without federation routes
// (what an embedder mounts with piper.Handler).
func (p *App) Handler(extra http.Handler) http.Handler {
	return homeOf(p).router(extra, controlplane.Routing{})
}

// seedProject creates a project owned by p as the Local Member of its Home,
// the way POST /projects does: the owner's own projects row first, then the
// directory entry (docs/design/control-execution-split.md §2).
func (p *App) seedProject(ctx context.Context, id string) error {
	if err := p.CreateProject(ctx, id); err != nil {
		return err
	}
	return homeOf(p).directory.Create(ctx, &project.Project{ID: id, Name: id, OwnerMemberID: project.LocalMemberID})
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
