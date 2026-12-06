package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/projectclient"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/security"
)

// localMemberClient is this process's execution plane as a Member: the
// project lifecycle RPCs (memberclient.Client) and the project HTTP stream
// (projectclient.StreamClient) into its Member project router, which
// serves every project API, the run domain included.
//
// Only a membertunnel.Endpoint calls it, after verifying the call's signed
// delegation: through the in-process transport for the Home's Local Member
// (localTransport) and through the gRPC tunnel in member mode
// (RunMemberTunnel). The Home never calls it directly
// (docs/design/control-execution-split.md §1).
type localMemberClient struct {
	p              *App
	projectHandler http.Handler
}

func (p *App) newLocalMember() *localMemberClient {
	return &localMemberClient{p: p, projectHandler: p.newMemberProjectRouter()}
}

// localTransport returns the in-process transport to this process's Local
// Member, for a Home whose id is homeID. Each transport signs with its own
// random key.
func (p *App) localTransport(homeID string) *membertunnel.InProcess {
	member := p.newLocalMember()
	return membertunnel.NewInProcess(homeID, member, member)
}

// RunMemberTunnel serves this execution plane as Member cfg.MemberID over
// the outbound gRPC tunnel to its Home until ctx ends, reconnecting on
// disconnect. Every call is verified by the Member endpoint against
// cfg.Token before it reaches the Member.
func (p *App) RunMemberTunnel(ctx context.Context, cfg membertunnel.Config) error {
	member := p.newLocalMember()
	return membertunnel.NewClient(cfg, member, member).Run(ctx)
}

func (l *localMemberClient) CreateProject(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
	return l.p.CreateProject(ctx, ref.ProjectID)
}

func (l *localMemberClient) DeleteProject(ctx context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
	return l.p.DeleteProject(ctx, ref.ProjectID)
}

// ServeProjectHTTP serves one relayed project request on the Member project
// router. It pins the project context to exactly what the verified
// delegation carries (ref, auth), never to anything the request itself
// says (docs/design/federation.md#trust-model). A project this Member has
// no row for answers 404.
func (l *localMemberClient) ServeProjectHTTP(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	if known, err := l.requireExecutionProject(ctx, ref.ProjectID); err != nil {
		return err
	} else if !known {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"project not found"}`))
		return nil
	}
	clone := req.Clone(ctx)
	urlCopy := *clone.URL
	clone.URL = &urlCopy
	if strings.HasPrefix(clone.URL.Path, "/api/projects/") {
		clone.URL.Path = strings.TrimPrefix(clone.URL.Path, "/api")
	}
	projectCtx := project.Context{ID: ref.ProjectID, OwnerMemberID: ref.MemberID, Role: auth.Role}
	httpCtx := project.WithContext(clone.Context(), projectCtx)
	if auth.ActorID != "" {
		httpCtx = security.WithIdentity(httpCtx, &security.Identity{ID: auth.ActorID})
	}
	clone = clone.WithContext(httpCtx)
	l.projectHandler.ServeHTTP(w, clone)
	return nil
}

// requireExecutionProject answers whether this Member has a row for
// projectID. The owner's row exists before the Home lists the project
// (CreateProject), so a project this Member does not know answers 404.
func (l *localMemberClient) requireExecutionProject(ctx context.Context, projectID string) (bool, error) {
	value, err := l.p.repos.Project.Get(ctx, projectID)
	return value != nil, err
}

var _ memberclient.Client = (*localMemberClient)(nil)
var _ projectclient.StreamClient = (*localMemberClient)(nil)
