// Package outbound owns one rule: may the server call a URL a user entered
// (a webhook or Slack alert destination, an MLflow tracking URI)?
//
// The default refuses http and every non-public address (loopback, private,
// link-local, unspecified, multicast, and the "localhost" names). The
// installation's `outbound:` config block can allow http and exempt named
// hosts or address ranges from the non-public block; it never restricts
// public destinations. CheckURL is the write-time check; Client re-checks
// every resolved address at dial time, so a name that later resolves to a
// non-public address (DNS rebinding) is refused too.
//
// Admin-configured endpoints (storage, stats backends, Jupyter, probes) are
// not user-entered and do not go through this package.
package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrRefused is matched (errors.Is) by every error that refuses a URL or a
// connection by policy. A refusal is a configuration problem: retrying it
// does not help.
var ErrRefused = errors.New("refused by the outbound policy")

type refusedError struct{ msg string }

func (e *refusedError) Error() string        { return e.msg }
func (e *refusedError) Is(target error) bool { return target == ErrRefused }

func refused(format string, args ...any) error {
	return &refusedError{msg: fmt.Sprintf(format, args...)}
}

// Policy is the installation's outbound policy, the `outbound:` config block.
type Policy struct {
	// AllowHTTP permits http:// in addition to https://.
	AllowHTTP bool `yaml:"allow_http" mapstructure:"allow_http"`
	// TrustedHosts are exact host names (case-insensitive, no wildcards)
	// exempt from the non-public address block, whatever they resolve to.
	TrustedHosts []string `yaml:"trusted_hosts" mapstructure:"trusted_hosts"`
	// TrustedCIDRs are address ranges exempt from the non-public address
	// block.
	TrustedCIDRs []string `yaml:"trusted_cidrs" mapstructure:"trusted_cidrs"`
}

// Validate checks the policy as configuration.
func (p Policy) Validate() error {
	for _, host := range p.TrustedHosts {
		if strings.TrimSpace(host) == "" {
			return fmt.Errorf("outbound.trusted_hosts must not contain empty values")
		}
	}
	for _, cidr := range p.TrustedCIDRs {
		if _, _, err := net.ParseCIDR(strings.TrimSpace(cidr)); err != nil {
			return fmt.Errorf("outbound.trusted_cidrs contains invalid CIDR %q", cidr)
		}
	}
	return nil
}

// CheckURL reports whether raw may be called: https (or http when
// allow_http), a host, no userinfo, and not a localhost name or a literal
// non-public address unless trusted. A host name is resolved only at dial
// time (Client).
func (p Policy) CheckURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return refused("invalid URL: %v", err)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !p.AllowHTTP {
			return refused("http is not allowed; use https or set outbound.allow_http in the server config")
		}
	default:
		return refused("URL must use https")
	}
	if u.Hostname() == "" {
		return refused("URL must include a host")
	}
	if u.User != nil {
		return refused("URL must not include userinfo")
	}
	host := normalizeHost(u.Hostname())
	if p.trustedHost(host) {
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return refused("%q is a local host name; to allow it add it to outbound.trusted_hosts in the server config", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		return p.checkIP(host, ip, true)
	}
	return nil
}

// checkIP refuses ip unless it is public or inside a trusted range. literal
// says whether host is the address itself or a name that resolved to it.
func (p Policy) checkIP(host string, ip net.IP, literal bool) error {
	if publicIP(ip) || p.trustedIP(ip) {
		return nil
	}
	if literal {
		return refused("%q is a non-public address; to allow it add it to outbound.trusted_cidrs in the server config", ip.String())
	}
	return refused("%q resolves to the non-public address %q; to allow it add the host to outbound.trusted_hosts or the address to outbound.trusted_cidrs in the server config", host, ip.String())
}

func (p Policy) trustedHost(host string) bool {
	for _, trusted := range p.TrustedHosts {
		if normalizeHost(trusted) == host {
			return true
		}
	}
	return false
}

func (p Policy) trustedIP(ip net.IP) bool {
	for _, cidr := range p.TrustedCIDRs {
		_, network, err := net.ParseCIDR(strings.TrimSpace(cidr))
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func normalizeHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

func publicIP(ip net.IP) bool {
	return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
}

// ClientOptions are the caller's settings for Client.
type ClientOptions struct {
	// Timeout bounds a whole request (http.Client.Timeout); zero means none.
	Timeout time.Duration
	// ResponseHeaderTimeout bounds the wait for response headers; zero
	// means none.
	ResponseHeaderTimeout time.Duration
	// RootCAPEM holds CA certificates trusted in addition to the system
	// pool.
	RootCAPEM string

	// resolver replaces net.DefaultResolver in tests.
	resolver resolver
}

type resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

const (
	dialTimeout         = 5 * time.Second
	tlsHandshakeTimeout = 5 * time.Second
)

// Client returns an HTTP client that refuses, at dial time, every address
// the policy refuses (each resolved address is checked, so a host name that
// resolves to a non-public address is refused unless trusted), never follows
// redirects, ignores proxy environment variables and requires TLS 1.2+.
// Callers check the URL with CheckURL first.
func (p Policy) Client(opts ClientOptions) (*http.Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if strings.TrimSpace(opts.RootCAPEM) != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(opts.RootCAPEM)) {
			return nil, fmt.Errorf("no valid PEM certificates found in the CA certificate")
		}
		tlsConfig.RootCAs = pool
	}
	lookup := opts.resolver
	if lookup == nil {
		lookup = net.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		TLSClientConfig:       tlsConfig,
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: opts.ResponseHeaderTimeout,
		IdleConnTimeout:       30 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := p.resolve(ctx, lookup, host)
			if err != nil {
				return nil, err
			}
			var dialErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				dialErr = err
			}
			return nil, dialErr
		},
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       opts.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// resolve returns host's addresses, refusing the host when any of them is
// refused: a trusted host is exempt; otherwise every address must be public
// or inside a trusted range.
func (p Policy) resolve(ctx context.Context, lookup resolver, host string) ([]net.IP, error) {
	name := normalizeHost(host)
	if ip := net.ParseIP(name); ip != nil {
		if p.trustedHost(name) {
			return []net.IP{ip}, nil
		}
		return []net.IP{ip}, p.checkIP(name, ip, true)
	}
	addrs, err := lookup.LookupIPAddr(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%q did not resolve to an address", name)
	}
	ips := make([]net.IP, 0, len(addrs))
	trusted := p.trustedHost(name)
	for _, addr := range addrs {
		if !trusted {
			if err := p.checkIP(name, addr.IP, false); err != nil {
				return nil, err
			}
		}
		ips = append(ips, addr.IP)
	}
	return ips, nil
}
