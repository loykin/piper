// Package app is the bundling root of one Piper process
// (docs/design/control-execution-split.md §1). It builds the planes the
// configuration asks for and connects them only through the Member
// boundary: a Home builds the control plane (internal/controlplane) and,
// when runtime.type is set, an execution plane (internal/execplane) that it
// wraps in a Member endpoint and hands to the control plane as the
// in-process transport of the Local Member. A Member builds only the
// execution plane. The root package piper is the public facade over it.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/store"
)

// ErrNoExecutionPlane answers an execution-plane call (runs, services,
// settings, the workload listener) on a control-plane-only Home.
var ErrNoExecutionPlane = errors.New("this Piper runs no execution plane (runtime.type is empty)")

// ErrNoControlPlane answers a control-plane call (Serve, Handler, the
// federation directory) on a Member.
var ErrNoControlPlane = errors.New("a Member runs no control plane")

// App is one Piper process: a Home (control plane, plus a Local Member when
// runtime.type is set) or a Member (execution plane only).
type App struct {
	cfg     Config
	control *controlplane.App // nil on a Member
	exec    *execplane.App    // nil on a control-plane-only Home
}

// ServeOption customizes Serve.
type ServeOption struct {
	// Extra is an additional http.Handler injected by the caller. It runs
	// before the piper API (auth, custom routes, etc.).
	Extra http.Handler

	// Addr overrides Config.Server.Addr when non-empty.
	Addr string

	// RemoteMembers is how the Home reaches its remote Members and learns
	// their connection state: the Home's tunnel server
	// (membertunnel.Server). Nil means the Home has no remote Members. The
	// Local Member, when this process has one, is always reached through the
	// in-process transport.
	RemoteMembers membertunnel.Remotes

	// ProjectOwner validates the Owner Member selected when creating a
	// project. Nil means controlplane.DefaultOwner with no remote Members:
	// the Local Member owns every project, and a Home without one answers
	// 400 for a create without owner_member_id.
	ProjectOwner project.OwnerResolver

	// HomeID enables Home-owned federation directory endpoints and is the
	// Home id every delegation is bound to. Empty keeps embedded servers
	// free of federation directory routes and binds delegations to
	// project.LocalHomeID.
	HomeID string
}

// New builds a Home: the control plane and, when cfg.Runtime.Type is set,
// the Local Member's execution plane, then seeds the default project on
// the Local Member. A Home without a runtime starts with an empty directory.
func New(cfg Config) (*App, error) {
	if err := cfg.validateBundle(); err != nil {
		return nil, err
	}
	control, err := controlplane.New(cfg.controlConfig())
	if err != nil {
		return nil, err
	}
	a := &App{cfg: cfg, control: control}
	if !cfg.HasExecutionPlane() {
		return a, nil
	}
	a.exec, err = execplane.New(cfg.execConfig())
	if err != nil {
		_ = control.Close()
		return nil, err
	}
	if err := control.EnsureDefaultProject(context.Background(), "", a.exec.InProcess(project.LocalHomeID)); err != nil {
		_ = a.Close()
		return nil, fmt.Errorf("ensure default project: %w", err)
	}
	return a, nil
}

// NewMember builds a Member: the execution plane only. It opens only the
// execution database and serves no control listener; its Home reaches it
// through RunMemberTunnel.
func NewMember(cfg Config) (*App, error) {
	if !cfg.HasExecutionPlane() {
		return nil, fmt.Errorf("a Member needs runtime.type")
	}
	if cfg.DB.Control != (store.DBConfig{}) {
		return nil, fmt.Errorf("db.control is not used by a Member")
	}
	if auth := cfg.Auth; auth.Factory != nil || auth.LoginRoutes != nil || auth.Authenticator != nil || auth.Authorizer != nil ||
		auth.UserDirectory != nil || auth.UserManager != nil || auth.ProjectMemberManager != nil {
		return nil, fmt.Errorf("auth capabilities need the control plane; a Member has none")
	}
	exec, err := execplane.New(cfg.execConfig())
	if err != nil {
		return nil, err
	}
	return &App{cfg: cfg, exec: exec}, nil
}

// Close stops both planes' background work and closes their databases.
func (a *App) Close() error {
	var errs []error
	if a.exec != nil {
		errs = append(errs, a.exec.Close())
	}
	if a.control != nil {
		errs = append(errs, a.control.Close())
	}
	return errors.Join(errs...)
}

// Config returns the configuration the App was built from.
func (a *App) Config() Config { return a.cfg }

// Execution returns the execution plane, or ErrNoExecutionPlane on a
// control-plane-only Home. Its methods are the execution-plane library API
// (runs, services, settings).
func (a *App) Execution() (*execplane.App, error) {
	if a.exec == nil {
		return nil, ErrNoExecutionPlane
	}
	return a.exec, nil
}

// routing is how the control plane reaches each project's owner: the Local
// Member over the in-process transport, built for the Home id delegations
// are bound to, and the remote Members over opt.RemoteMembers.
func (a *App) routing(opt ServeOption) controlplane.Routing {
	routing := controlplane.Routing{HomeID: opt.HomeID, Remote: opt.RemoteMembers, Owner: opt.ProjectOwner}
	if a.exec != nil {
		homeID := opt.HomeID
		if homeID == "" {
			homeID = project.LocalHomeID
		}
		routing.Local = a.exec.InProcess(homeID)
	}
	return routing
}

// Serve runs the control listener (UI and /api on Config.Server.Addr or
// opt.Addr) and, with a Local Member, its workload listener (/store,
// /metrics, /health on Config.Runtime.WorkloadAddr), until ctx ends or one
// of them fails. Both use server.tls.
func (a *App) Serve(ctx context.Context, opt ServeOption) error {
	if a.control == nil {
		return fmt.Errorf("serve: %w; use ServeWorkload", ErrNoControlPlane)
	}
	routing := a.routing(opt)
	if a.exec == nil {
		return a.control.Serve(ctx, opt.Addr, opt.Extra, routing)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 2)
	go func() { errCh <- a.control.Serve(ctx, opt.Addr, opt.Extra, routing) }()
	go func() { errCh <- a.exec.ServeWorkload(ctx) }()
	err := <-errCh
	cancel()
	if second := <-errCh; err == nil {
		err = second
	}
	return err
}

// Handler returns the control-plane HTTP handler (UI, /api, the project
// relay) for mounting on a caller-owned http.Server. It serves no workload
// route; mount WorkloadHandler on the address runtime.workload_url points
// at. A Member has no control plane: its Handler answers 404.
//
//	mux.Handle("/piper/", http.StripPrefix("/piper", p.Handler(nil)))
func (a *App) Handler(extra http.Handler) http.Handler {
	if a.control == nil {
		return http.NotFoundHandler()
	}
	return a.control.Handler(extra, a.routing(ServeOption{}))
}

// WorkloadHandler returns the execution plane's workload router (/store for
// docker and k8s, /metrics, /health). Without an execution plane it
// answers 404.
func (a *App) WorkloadHandler() http.Handler {
	if a.exec == nil {
		return http.NotFoundHandler()
	}
	return a.exec.WorkloadHandler()
}

// ServeWorkload serves only the workload listener; a Member runs it beside
// RunMemberTunnel.
func (a *App) ServeWorkload(ctx context.Context) error {
	if a.exec == nil {
		return ErrNoExecutionPlane
	}
	return a.exec.ServeWorkload(ctx)
}

// RunMemberTunnel serves the execution plane as federation Member cfg over
// the outbound tunnel to its Home until ctx ends.
func (a *App) RunMemberTunnel(ctx context.Context, cfg membertunnel.Config) error {
	if a.exec == nil {
		return ErrNoExecutionPlane
	}
	return a.exec.RunMemberTunnel(ctx, cfg)
}

// SyncFederationMembers reconciles a Home's Member directory with memberIDs.
func (a *App) SyncFederationMembers(ctx context.Context, homeID string, memberIDs []string) error {
	if a.control == nil {
		return ErrNoControlPlane
	}
	return a.control.SyncFederationMembers(ctx, homeID, memberIDs)
}

// RecordFederationMemberConnection appends a Member's connection audit event.
func (a *App) RecordFederationMemberConnection(ctx context.Context, homeID, memberID string, connected bool) error {
	if a.control == nil {
		return ErrNoControlPlane
	}
	return a.control.RecordFederationMemberConnection(ctx, homeID, memberID, connected)
}

// HasLocalMember reports whether this Home runs a Local Member.
func (a *App) HasLocalMember() bool { return a.control != nil && a.exec != nil }
