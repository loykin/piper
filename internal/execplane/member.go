package execplane

import (
	"context"
	"net/http"
	"strings"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/internal/security"
)

// member is this execution plane as a Member: the project lifecycle RPCs
// (memberclient.Client) and the HTTP stream (projectclient.StreamClient)
// into its Member routers, which serve every project API (the run domain
// included) and the Member-scoped system routes.
//
// It is unexported: only a membertunnel.Endpoint calls it, after verifying
// the call's signed delegation, through the in-process transport
// (InProcess) or the gRPC tunnel (RunMemberTunnel). Nothing else in the
// process reaches it (docs/design/control-execution-split.md §1).
type member struct {
	p              *App
	projectHandler http.Handler
	systemHandler  http.Handler
}

func (p *App) newMember() *member {
	return &member{p: p, projectHandler: p.newMemberProjectRouter(), systemHandler: p.newMemberSystemRouter()}
}

// InProcess returns the in-process transport to this execution plane as the
// Local Member of Home homeID. The bundling root (internal/app) hands it to
// the control plane; each transport signs with its own random key.
func (p *App) InProcess(homeID string) *membertunnel.InProcess {
	m := p.newMember()
	return membertunnel.NewInProcess(homeID, m, m)
}

// RunMemberTunnel serves this execution plane as Member cfg.MemberID over
// the outbound gRPC tunnel to its Home until ctx ends, reconnecting on
// disconnect. Every call is verified by the Member endpoint against
// cfg.Token before it reaches the Member.
func (p *App) RunMemberTunnel(ctx context.Context, cfg membertunnel.Config) error {
	m := p.newMember()
	return membertunnel.NewClient(cfg, m, m).Run(ctx)
}

func (m *member) CreateProject(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
	return m.p.CreateProject(ctx, ref.ProjectID)
}

func (m *member) DeleteProject(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
	return m.p.DeleteProject(ctx, ref.ProjectID)
}

// ServeProjectHTTP serves one relayed request. A delegation for a project
// (ref.ProjectID set) reaches only the Member project router, with the
// project context pinned to exactly what the verified delegation carries
// (ref, auth), never to anything the request itself says
// (docs/design/federation.md#trust-model); a project this Member has no row
// for answers 404. A system delegation (empty ref.ProjectID, which the Home
// issues only to system admins) reaches only the Member system router
// (/system/…) and needs the admin role
// (docs/design/control-execution-split.md §5, §7).
func (m *member) ServeProjectHTTP(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	clone := req.Clone(ctx)
	urlCopy := *clone.URL
	clone.URL = &urlCopy
	httpCtx := clone.Context()
	if auth.ActorID != "" {
		httpCtx = security.WithIdentity(httpCtx, &security.Identity{ID: auth.ActorID})
	}
	if ref.ProjectID == "" {
		if auth.Role != security.ProjectRoleAdmin {
			writeJSONError(w, http.StatusForbidden, "system admin required")
			return nil
		}
		m.systemHandler.ServeHTTP(w, clone.WithContext(httpCtx))
		return nil
	}
	if known, err := m.requireExecutionProject(ctx, ref.ProjectID); err != nil {
		return err
	} else if !known {
		writeJSONError(w, http.StatusNotFound, "project not found")
		return nil
	}
	if strings.HasPrefix(clone.URL.Path, "/api/projects/") {
		clone.URL.Path = strings.TrimPrefix(clone.URL.Path, "/api")
	}
	httpCtx = project.WithContext(httpCtx, project.Context{ID: ref.ProjectID, OwnerMemberID: ref.MemberID, Role: auth.Role})
	m.projectHandler.ServeHTTP(w, clone.WithContext(httpCtx))
	return nil
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":"` + message + `"}`))
}

// requireExecutionProject answers whether this Member has a row for
// projectID. The owner's row exists before the Home lists the project
// (CreateProject), so a project this Member does not know answers 404.
func (m *member) requireExecutionProject(ctx context.Context, projectID string) (bool, error) {
	value, err := m.p.repos.Project.Get(ctx, projectID)
	return value != nil, err
}

var _ memberclient.Client = (*member)(nil)
var _ projectclient.StreamClient = (*member)(nil)
