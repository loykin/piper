package hostserver

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
)

// port returns the port s starts with: its own, or without one a port of the
// range that nothing on this host listens on. Never that of an active server,
// which may not listen yet. It is called with r.mu held.
func (r *Runtime) port(s Server) (int, error) {
	holders := make(map[int]string, len(r.servers))
	for _, a := range r.servers {
		holders[a.Port] = a.Name
	}
	if s.Port != 0 {
		if holder, taken := holders[s.Port]; taken {
			return 0, fmt.Errorf("%q cannot use port %d: %q has it", s.Name, s.Port, holder)
		}
		return s.Port, nil
	}
	first, last, err := parsePortRange(r.portRange)
	if err != nil {
		return 0, err
	}
	for port := first; port <= last; port++ {
		if _, taken := holders[port]; !taken && portFree(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("%q cannot start: no available port in range %s", s.Name, r.portRange)
}

// portProbes are the binds portFree tries. Servers bind loopback or every
// interface, so a port counts as free only when the IPv4 wildcard, IPv4 loopback
// and IPv6 wildcard binds all succeed. Probing loopback alone is not enough: on
// macOS (BSD bind rules with SO_REUSEADDR) a 127.0.0.1 bind succeeds while another
// socket, such as the server's own workload listener on ":port", holds the wildcard.
var portProbes = []struct{ network, host string }{
	{"tcp4", "0.0.0.0"},
	{"tcp4", "127.0.0.1"},
	{"tcp6", "::"},
}

// portFree reports whether nothing on this host listens on port. A host
// without IPv6 skips the IPv6 probe; any other bind error means in use.
func portFree(port int) bool {
	for _, probe := range portProbes {
		ln, err := net.Listen(probe.network, net.JoinHostPort(probe.host, strconv.Itoa(port)))
		if err != nil {
			if probe.network == "tcp6" && !errors.Is(err, syscall.EADDRINUSE) {
				continue
			}
			return false
		}
		_ = ln.Close()
	}
	return true
}

func parsePortRange(s string) (int, int, error) {
	parts := strings.SplitN(s, "-", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid port_range %q: expected START-END", s)
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || start <= 0 || end < start {
		return 0, 0, fmt.Errorf("invalid port_range %q", s)
	}
	return start, end, nil
}
