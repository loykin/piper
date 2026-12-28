package membertunnel

import "time"

// ConnectionState is whether the Home can reach a Member now. It is runtime
// state: the tunnel server keeps it in memory, so after a Home restart every
// remote Member is never_connected until it enrolls again
// (docs/design/federation.md#connection-state).
type ConnectionState string

const (
	// ConnectionConnected: the Member has a live connection (a remote Member
	// enrolled over the tunnel, or the Home's own Local Member).
	ConnectionConnected ConnectionState = "connected"
	// ConnectionDisconnected: the Member was connected since this Home
	// started and its connection has ended.
	ConnectionDisconnected ConnectionState = "disconnected"
	// ConnectionNeverConnected: the Member has not enrolled since this Home
	// started.
	ConnectionNeverConnected ConnectionState = "never_connected"
)

// Connection is a Member's connection state as the Home knows it. Its JSON
// fields are part of the federation members API.
type Connection struct {
	State ConnectionState
	// Runtime is the runtime.type the Member named when the current
	// connection, or the last one when disconnected, was accepted. Empty for
	// never_connected.
	Runtime string
	// ConnectedAt is when the current connection, or the last one when
	// disconnected, was accepted. Nil for never_connected and for the Local
	// Member, which has no tunnel connection.
	ConnectedAt *time.Time
	// DisconnectedAt is when the last connection ended; set only while
	// disconnected.
	DisconnectedAt *time.Time
}

// LocalConnection is the Local Member's state: it runs in the Home's own
// process, so it is connected whenever the Home is up. runtime is its
// runtime.type.
func LocalConnection(runtime string) Connection {
	return Connection{State: ConnectionConnected, Runtime: runtime}
}

// Remotes is what a Home knows of its remote Members: the transport of each
// connected one and each one's connection state. Server implements it.
type Remotes interface {
	// Client returns the transport of a connected Member.
	Client(memberID string) (Transport, bool)
	// Connection returns a Member's connection state; an id that has not
	// enrolled since the Home started is never_connected.
	Connection(memberID string) Connection
}
