package membertunnel

import (
	"context"
	"testing"
	"time"
)

// TestServerConnectionState walks a Member through the states the tunnel
// server reports: never_connected until it enrolls, connected with
// connected_at while its connection lives, disconnected with both times once
// it ends, and connected again (without disconnected_at) after it re-enrolls.
func TestServerConnectionState(t *testing.T) {
	srv, addr, ca := startTestServer(t, ServerConfig{HomeID: "home-1", Tokens: map[string]string{"member-1": "secret"}})

	if got := srv.Connection("member-1"); got.State != ConnectionNeverConnected || got.Runtime != "" || got.ConnectedAt != nil || got.DisconnectedAt != nil {
		t.Fatalf("before enrollment: %+v, want never_connected without runtime or times", got)
	}
	if got := srv.Connection("member-unknown"); got.State != ConnectionNeverConnected {
		t.Fatalf("unknown member: %+v, want never_connected", got)
	}

	connect := func(runtime string) context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		cli := NewClient(Config{HomeURL: "https://" + addr, CAFile: ca, HomeID: "home-1", MemberID: "member-1", Token: "secret", Runtime: runtime}, &fakeMember{}, nil)
		go func() { _ = cli.Run(ctx) }()
		if !waitUntilTunnel(2*time.Second, func() bool { return srv.Connection("member-1").State == ConnectionConnected }) {
			cancel()
			t.Fatal("member never connected")
		}
		return cancel
	}

	start := time.Now().UTC()
	disconnect := connect("docker")
	first := srv.Connection("member-1")
	if first.Runtime != "docker" || first.ConnectedAt == nil || first.ConnectedAt.Before(start.Add(-time.Second)) || first.DisconnectedAt != nil {
		t.Fatalf("connected: %+v, want the runtime and connected_at set and no disconnected_at", first)
	}

	disconnect()
	if !waitUntilTunnel(2*time.Second, func() bool { return srv.Connection("member-1").State == ConnectionDisconnected }) {
		t.Fatal("member never reported disconnected")
	}
	ended := srv.Connection("member-1")
	if ended.Runtime != "docker" || ended.ConnectedAt == nil || !ended.ConnectedAt.Equal(*first.ConnectedAt) || ended.DisconnectedAt == nil || ended.DisconnectedAt.Before(*ended.ConnectedAt) {
		t.Fatalf("disconnected: %+v, want the last runtime and connected_at and a later disconnected_at", ended)
	}
	if _, ok := srv.Client("member-1"); ok {
		t.Fatal("a disconnected member still has a transport")
	}

	defer connect("k8s")()
	again := srv.Connection("member-1")
	if again.Runtime != "k8s" || again.DisconnectedAt != nil || again.ConnectedAt == nil || again.ConnectedAt.Before(*ended.DisconnectedAt) {
		t.Fatalf("reconnected: %+v, want the new runtime and connected_at and no disconnected_at", again)
	}
}

func TestLocalConnectionIsConnected(t *testing.T) {
	if got := LocalConnection("baremetal"); got.State != ConnectionConnected || got.Runtime != "baremetal" || got.ConnectedAt != nil || got.DisconnectedAt != nil {
		t.Fatalf("LocalConnection() = %+v", got)
	}
}
