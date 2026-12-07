package commands

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	piper "github.com/loykin/piper"
	cliconfig "github.com/loykin/piper/cmd/piper/config"
	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/project"
	"github.com/spf13/cobra"
	"google.golang.org/grpc"
)

func newServerCmd(loader *cliconfig.Loader, factory PiperFactory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "server",
		Short:   "start the piper API server",
		PreRunE: makePreRunE(loader),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := loader.Load()
			if err != nil {
				return err
			}
			if err := cliconfig.ValidateServer(root); err != nil {
				return err
			}
			p, err := factory()
			if err != nil {
				return err
			}
			defer func() { _ = p.Close() }()

			if root.Deployment.Mode == cliconfig.DeploymentModeMember {
				return runMemberMode(root, p)
			}

			return runHomeMode(root, p)
		},
	}

	return cmd
}

// runHomeMode serves the user-facing Home API on server.http_addr and, when
// runtime.type is set, the Local Member's workload listener on
// runtime.workload_addr (piper.Serve starts both). When tunnel_addr is set
// it also accepts enrolled Member connections and routes each project's
// requests to the owner Member chosen when the project was created. A Home
// without a runtime has no Local Member: every project names a remote
// owner (docs/design/control-execution-split.md §4).
func runHomeMode(root cliconfig.RootConfig, p *piper.Piper) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	homeID := root.Home.ID
	if homeID == "" {
		homeID = project.LocalHomeID
	}
	hasLocal := root.Runtime.Type != ""
	memberIDs := make([]string, 0, len(root.Home.Members)+1)
	if hasLocal {
		memberIDs = append(memberIDs, project.LocalMemberID)
	}
	remote := make(map[string]bool, len(root.Home.Members))
	for memberID := range root.Home.Members {
		memberIDs = append(memberIDs, memberID)
		remote[memberID] = true
	}
	if err := p.SyncFederationMembers(ctx, homeID, memberIDs); err != nil {
		return fmt.Errorf("sync federation members: %w", err)
	}

	opt := piper.ServeOption{Addr: cliconfig.HTTPAddr(root), HomeID: homeID}
	if root.Home.TunnelAddr == "" {
		return p.Serve(ctx, opt)
	}

	listener, err := net.Listen("tcp", root.Home.TunnelAddr)
	if err != nil {
		return fmt.Errorf("listen for member tunnel on %s: %w", root.Home.TunnelAddr, err)
	}
	defer func() { _ = listener.Close() }()

	tunnelServer := membertunnel.NewServer(membertunnel.ServerConfig{
		HomeID: root.Home.ID,
		Tokens: root.Home.Members,
		OnConnectionChanged: func(ctx context.Context, homeID, memberID string, connected bool) error {
			return p.SetFederationMemberConnected(ctx, homeID, memberID, connected)
		},
	})
	for _, warning := range enrollmentTokenWarnings(root) {
		slog.Warn(warning)
	}
	grpcOptions, err := tunnelServerOptions(root)
	if err != nil {
		return err
	}
	grpcServer := grpc.NewServer(grpcOptions...)
	agentpb.RegisterMemberTunnelServiceServer(grpcServer, tunnelServer)

	// The Local Member is reached through the in-process transport; the
	// tunnel adds the remote Members. One routing rule covers both.
	opt.RemoteMember = tunnelServer.Client
	opt.ProjectOwner = piper.DefaultProjectOwner(hasLocal, remote)

	errCh := make(chan error, 2)
	go func() {
		slog.Info("home mode: member tunnel listening", "addr", listener.Addr().String(), "home_id", root.Home.ID)
		errCh <- grpcServer.Serve(listener)
	}()
	go func() { errCh <- p.Serve(ctx, opt) }()

	firstErr := <-errCh
	cancel()
	grpcServer.Stop()
	secondErr := <-errCh
	for _, serveErr := range []error{firstErr, secondErr} {
		if serveErr != nil && serveErr != grpc.ErrServerStopped {
			return serveErr
		}
	}
	return nil
}

// tunnelServerOptions selects the Home tunnel listener's transport
// (docs/design/federation.md#trust-model): plaintext with
// home.allow_insecure_tunnel, otherwise TLS with server.tls when it is
// enabled, or with the certificate the Home generates once in
// server.data_dir.
func tunnelServerOptions(root cliconfig.RootConfig) ([]grpc.ServerOption, error) {
	if root.Home.AllowInsecureTunnel {
		slog.Warn("home.allow_insecure_tunnel: the Member tunnel listener serves PLAINTEXT. Its traffic is readable by anyone on the path, and an on-path attacker can relay a Member's enrollment. Use it only behind a TLS-terminating proxy or on a trusted network.", "addr", root.Home.TunnelAddr)
		return membertunnel.InsecureServerOptions(), nil
	}
	if root.Server.TLS.Enabled {
		certificate, err := tls.LoadX509KeyPair(root.Server.TLS.CertFile, root.Server.TLS.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load member tunnel TLS certificate (server.tls): %w", err)
		}
		return membertunnel.ServerOptions(certificate), nil
	}
	certificate, created, err := membertunnel.LoadOrCreateCertificate(root.Server.DataDir)
	if err != nil {
		return nil, err
	}
	if created {
		slog.Info("generated the member tunnel's self-signed certificate", "dir", root.Server.DataDir)
	}
	return membertunnel.ServerOptions(certificate), nil
}

// enrollmentTokenWarnings names each configured enrollment token shorter
// than membertunnel.MinTokenBytes: the Home's home.members entries, or a
// Member's home.enrollment_token. A short token works, but a captured
// enrollment proof lets an attacker test guesses at it offline.
func enrollmentTokenWarnings(root cliconfig.RootConfig) []string {
	const advice = "is shorter than %d bytes, so a captured enrollment proof lets an attacker guess it offline; generate one with `piper member token`"
	var warnings []string
	if root.Deployment.Mode == cliconfig.DeploymentModeMember {
		if len(root.Home.EnrollmentToken) < membertunnel.MinTokenBytes {
			warnings = append(warnings, fmt.Sprintf("home.enrollment_token "+advice, membertunnel.MinTokenBytes))
		}
		return warnings
	}
	memberIDs := make([]string, 0, len(root.Home.Members))
	for memberID := range root.Home.Members {
		memberIDs = append(memberIDs, memberID)
	}
	sort.Strings(memberIDs)
	for _, memberID := range memberIDs {
		if len(root.Home.Members[memberID]) < membertunnel.MinTokenBytes {
			warnings = append(warnings, fmt.Sprintf("home.members[%s] token "+advice, memberID, membertunnel.MinTokenBytes))
		}
	}
	return warnings
}

// runMemberMode connects p to its configured Home over an outbound tunnel
// (docs/design/federation.md) and serves the Home's verified calls from it
// (piper.RunMemberTunnel). Unlike home mode, it never calls p.Serve — a
// Member exposes no user API or UI. It does serve its workload listener
// (/store, /metrics, /health) on runtime.workload_addr with server.tls, so
// its own containers and pods reach its own store at its
// runtime.workload_url.
// Either one stopping stops the other.
func runMemberMode(root cliconfig.RootConfig, p *piper.Piper) error {
	memberID := resolveMemberID(root)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	tunnel := piper.MemberTunnelConfig{
		HomeURL:  root.Home.URL,
		HomeID:   root.Home.ID,
		MemberID: memberID,
		Token:    root.Home.EnrollmentToken,
		CAFile:   root.Home.CAFile,
	}

	for _, warning := range enrollmentTokenWarnings(root) {
		slog.Warn(warning)
	}
	slog.Info("member mode: connecting to home", "home_url", root.Home.URL, "home_id", root.Home.ID, "member_id", memberID)
	errCh := make(chan error, 2)
	go func() { errCh <- p.RunMemberTunnel(ctx, tunnel) }()
	go func() { errCh <- p.ServeWorkload(ctx) }()
	err := <-errCh
	cancel()
	if second := <-errCh; err == nil {
		err = second
	}
	return err
}

// resolveMemberID returns deployment.member_id, or a stable hostname-derived
// default when unset.
func resolveMemberID(root cliconfig.RootConfig) string {
	if root.Deployment.MemberID != "" {
		return root.Deployment.MemberID
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "member"
	} else {
		host = "member-" + host
	}
	return sanitizeName(host)
}

// sanitizeName converts an arbitrary string into a DNS-label-safe
// identifier: lowercase, [a-z0-9-] only, at most 63 characters.
func sanitizeName(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > 63 {
		name = strings.TrimRight(name[:63], "-")
	}
	return name
}
