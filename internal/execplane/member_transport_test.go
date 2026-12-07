package execplane

import (
	"context"
	"net"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/store"
	sqlitestore "github.com/loykin/piper/internal/store/controlstore/sqlite"
	"github.com/loykin/piper/internal/testutil"
)

// testHomeID is the Home id of every test Home that has remote Members.
const testHomeID = "home-1"

// tunnelHome is a Home's tunnel server on a loopback TLS gRPC listener.
type tunnelHome struct {
	server *membertunnel.Server
	addr   string
	caFile string // the CA a Member trusts the Home's certificate with
	tokens map[string]string
}

// startTunnelHome starts a Home tunnel server for testHomeID that enrolls
// the Members in tokens (member id → enrollment token).
func startTunnelHome(t *testing.T, tokens map[string]string) *tunnelHome {
	t.Helper()
	srv := membertunnel.NewServer(membertunnel.ServerConfig{HomeID: testHomeID, Tokens: tokens})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := testutil.TLSCert(t)
	options, err := membertunnel.ServerOptions(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(options...)
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)
	return &tunnelHome{server: srv, addr: lis.Addr().String(), caFile: certFile, tokens: tokens}
}

// enroll connects member to the Home as memberID over the real tunnel
// (App.RunMemberTunnel, as member mode does) and waits until the Home sees
// it.
func (h *tunnelHome) enroll(t *testing.T, member *App, memberID, token string) membertunnel.Transport {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = member.RunMemberTunnel(ctx, membertunnel.Config{HomeURL: "https://" + h.addr, CAFile: h.caFile, HomeID: testHomeID, MemberID: memberID, Token: token})
	}()
	return h.await(t, memberID)
}

// enrollImpl is enroll for a Member implementation built by the test (for
// example one whose project router has an extra route).
func (h *tunnelHome) enrollImpl(t *testing.T, member *member, memberID, token string) membertunnel.Transport {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client := membertunnel.NewClient(membertunnel.Config{HomeURL: "https://" + h.addr, CAFile: h.caFile, HomeID: testHomeID, MemberID: memberID, Token: token}, member, member)
	go func() { _ = client.Run(ctx) }()
	return h.await(t, memberID)
}

func (h *tunnelHome) await(t *testing.T, memberID string) membertunnel.Transport {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if transport, ok := h.server.Client(memberID); ok {
			return transport
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Member %s never enrolled with the Home tunnel", memberID)
	return nil
}

// homeRouter builds a Home router (as `piper server` does with a tunnel)
// that reaches the Local Member in-process and the remote Members through
// h.
func (h *tunnelHome) homeRouter(t *testing.T, home *App) *gin.Engine {
	t.Helper()
	members := []string{project.LocalMemberID}
	for memberID := range h.tokens {
		members = append(members, memberID)
	}
	control := homeOf(home)
	if err := control.control.SyncFederationMembers(context.Background(), testHomeID, members); err != nil {
		t.Fatal(err)
	}
	return control.router(nil, controlplane.Routing{HomeID: testHomeID, Remote: h.server.Client, Owner: acceptRequestedOwner}).(*gin.Engine)
}

// acceptRequestedOwner is the Home's owner resolver for these tests: the
// requested owner_member_id is the owner.
func acceptRequestedOwner(_, requested string) (string, error) { return requested, nil }

// isProxyRoute reports whether a Member router path is one of the browser
// proxies, which the Home serves under /projects/{p}/… rather than /api.
func isProxyRoute(path string) bool {
	return strings.Contains(path, "/proxy/") || strings.Contains(path, "/services/predict/")
}

// homeVisibleRoutes is every route a client can reach through the Home:
// the Home's own routes plus the Member project router's routes at the
// path the Home relays them from (/api/projects/{p}/… for the JSON API,
// /projects/{p}/… for the browser proxies) and the Member system router's
// routes at /api/system/federation/members/{m}/…. Sorted and deduplicated.
func homeVisibleRoutes(home *App, engine *gin.Engine) []gin.RouteInfo {
	seen := map[string]bool{}
	var out []gin.RouteInfo
	add := func(route gin.RouteInfo) {
		if key := route.Method + " " + route.Path; !seen[key] {
			seen[key] = true
			out = append(out, route)
		}
	}
	for _, route := range engine.Routes() {
		if strings.HasPrefix(route.Path, "/api/system/federation/members/:member_id/") {
			continue // the relay to each Member's system router, listed below
		}
		add(route)
	}
	for _, route := range home.newMemberProjectRouter().(*gin.Engine).Routes() {
		if !isProxyRoute(route.Path) {
			route.Path = "/api" + route.Path
		}
		add(route)
	}
	for _, route := range home.newMemberSystemRouter().(*gin.Engine).Routes() {
		route.Path = "/api/system/federation/members/:member_id" + strings.TrimPrefix(route.Path, "/system")
		add(route)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// builtInAuthFactory wires the built-in auth provider over the control
// database, as `piper server` does.
func builtInAuthFactory(deps controlplane.AuthDependencies) (controlplane.AuthConfig, error) {
	users := sqlitestore.NewUserRepo(deps.Executor, store.PrimarySource)
	members := sqlitestore.NewMemberRepo(deps.Executor, store.PrimarySource)
	sessions := sqlitestore.NewSessionRepo(deps.Executor, store.PrimarySource)
	provider := auth.New(auth.Config{SigningKey: []byte("test-signing-key-0123456789abcdef")}, users, members, sessions)
	return controlplane.AuthConfig{LoginRoutes: auth.NewHandler(provider, provider, false), Authenticator: provider, Authorizer: provider, UserDirectory: provider, UserManager: provider, ProjectMemberManager: provider}, nil
}
