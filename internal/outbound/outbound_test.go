package outbound

import (
	"context"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	if err := (Policy{TrustedHosts: []string{"mlflow.internal"}, TrustedCIDRs: []string{"10.0.0.0/8", "fd00::/8"}}).Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	if err := (Policy{TrustedHosts: []string{" "}}).Validate(); err == nil || !strings.Contains(err.Error(), "outbound.trusted_hosts") {
		t.Fatalf("empty trusted host: %v", err)
	}
	if err := (Policy{TrustedCIDRs: []string{"10.0.0.5"}}).Validate(); err == nil || !strings.Contains(err.Error(), "outbound.trusted_cidrs") {
		t.Fatalf("invalid CIDR: %v", err)
	}
}

func TestCheckURLDefaultPolicy(t *testing.T) {
	var p Policy
	for _, raw := range []string{
		"https://hooks.slack.com/services/x",
		"https://example.com:8443/hook?a=b",
		"https://8.8.8.8/hook",
		"https://[2001:4860:4860::8888]/hook",
		"https://mlflow.internal", // a name is resolved only at dial time
	} {
		if err := p.CheckURL(raw); err != nil {
			t.Errorf("CheckURL(%q) = %v, want nil", raw, err)
		}
	}
	for _, tc := range []struct{ raw, wantKey string }{
		{"http://example.com/hook", "outbound.allow_http"},
		{"ftp://example.com/hook", "https"},
		{"https:///hook", "host"},
		{"https://user:pass@example.com/hook", "userinfo"},
		{"https://localhost/hook", "outbound.trusted_hosts"},
		{"https://LocalHost./hook", "outbound.trusted_hosts"},
		{"https://api.localhost/hook", "outbound.trusted_hosts"},
		{"https://127.0.0.1/hook", "outbound.trusted_cidrs"},
		{"https://10.0.0.5/hook", "outbound.trusted_cidrs"},
		{"https://172.16.0.1/hook", "outbound.trusted_cidrs"},
		{"https://192.168.1.10:5000", "outbound.trusted_cidrs"},
		{"https://169.254.169.254/latest/meta-data", "outbound.trusted_cidrs"},
		{"https://0.0.0.0/hook", "outbound.trusted_cidrs"},
		{"https://224.0.0.1/hook", "outbound.trusted_cidrs"},
		{"https://[::1]/hook", "outbound.trusted_cidrs"},
		{"https://[fd00::1]/hook", "outbound.trusted_cidrs"},
		{"https://[fe80::1]/hook", "outbound.trusted_cidrs"},
		{"https://[::ffff:127.0.0.1]/hook", "outbound.trusted_cidrs"},
	} {
		err := p.CheckURL(tc.raw)
		if err == nil || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), tc.wantKey) {
			t.Errorf("CheckURL(%q) = %v, want a refusal naming %q", tc.raw, err, tc.wantKey)
		}
	}
}

func TestCheckURLOverrides(t *testing.T) {
	p := Policy{AllowHTTP: true, TrustedHosts: []string{"MLflow.Internal.", "localhost", "10.9.9.9"}, TrustedCIDRs: []string{"10.0.0.0/24", "fd00::/8"}}
	for _, raw := range []string{
		"http://example.com/hook",
		"https://mlflow.internal",
		"http://localhost:5000",
		"https://10.0.0.5/hook",
		"https://10.9.9.9/hook",
		"https://[fd00::1]/hook",
	} {
		if err := p.CheckURL(raw); err != nil {
			t.Errorf("CheckURL(%q) = %v, want nil", raw, err)
		}
	}
	for _, raw := range []string{
		"https://10.0.1.5/hook", // outside the trusted range
		"https://api.localhost/hook",
		"https://user@mlflow.internal",
	} {
		if err := p.CheckURL(raw); err == nil {
			t.Errorf("CheckURL(%q) accepted", raw)
		}
	}
	// Trusting a private host does not restrict public destinations.
	if err := p.CheckURL("https://hooks.slack.com/x"); err != nil {
		t.Errorf("public URL refused with a trusted host configured: %v", err)
	}
}

type fakeResolver map[string][]string

func (f fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	out := make([]net.IPAddr, 0, len(ips))
	for _, ip := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
	}
	return out, nil
}

// newLocalServer serves on 127.0.0.1 and returns a URL that names it by
// rebind.example, which the fake resolver maps to 127.0.0.1: a public
// looking name that resolves to a loopback address at dial time.
func newLocalServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return srv, "http://rebind.example:" + u.Port() + "/"
}

func get(t *testing.T, p Policy, opts ClientOptions, raw string) error {
	t.Helper()
	if err := p.CheckURL(raw); err != nil {
		t.Fatalf("CheckURL(%q) = %v; the dial-time check is under test", raw, err)
	}
	client, err := p.Client(opts)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(raw)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func TestClientRefusesRebindingAtDialTime(t *testing.T) {
	_, raw := newLocalServer(t)
	opts := ClientOptions{Timeout: 5 * time.Second, resolver: fakeResolver{"rebind.example": {"127.0.0.1"}}}

	err := get(t, Policy{AllowHTTP: true}, opts, raw)
	if err == nil || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "outbound.trusted_hosts") {
		t.Fatalf("default policy: err = %v, want a dial-time refusal naming outbound.trusted_*", err)
	}
	if err := get(t, Policy{AllowHTTP: true, TrustedHosts: []string{"rebind.example"}}, opts, raw); err != nil {
		t.Fatalf("trusted host: %v", err)
	}
	if err := get(t, Policy{AllowHTTP: true, TrustedCIDRs: []string{"127.0.0.0/8"}}, opts, raw); err != nil {
		t.Fatalf("trusted CIDR: %v", err)
	}
}

// One non-public address among several resolved ones refuses the host.
func TestClientRefusesMixedResolution(t *testing.T) {
	_, raw := newLocalServer(t)
	opts := ClientOptions{Timeout: 5 * time.Second, resolver: fakeResolver{"rebind.example": {"8.8.8.8", "127.0.0.1"}}}
	if err := get(t, Policy{AllowHTTP: true}, opts, raw); !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want refusal", err)
	}
}

func TestClientLiteralAddress(t *testing.T) {
	srv, _ := newLocalServer(t)
	opts := ClientOptions{Timeout: 5 * time.Second}
	client, err := Policy{AllowHTTP: true}.Client(opts)
	if err != nil {
		t.Fatal(err)
	}
	// The dial-time check holds even for a caller that skipped CheckURL.
	if _, err := client.Get(srv.URL); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "outbound.trusted_cidrs") {
		t.Fatalf("literal loopback: err = %v, want refusal naming outbound.trusted_cidrs", err)
	}
	if err := get(t, Policy{AllowHTTP: true, TrustedCIDRs: []string{"127.0.0.1/32"}}, opts, srv.URL); err != nil {
		t.Fatalf("trusted literal: %v", err)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://169.254.169.254/", http.StatusFound)
	}))
	defer srv.Close()
	client, err := Policy{AllowHTTP: true, TrustedCIDRs: []string{"127.0.0.1/32"}}.Client(ClientOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want the redirect itself", resp.StatusCode)
	}
}

func TestClientRootCAPEM(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	p := Policy{TrustedCIDRs: []string{"127.0.0.1/32"}}

	if err := get(t, p, ClientOptions{Timeout: 5 * time.Second}, srv.URL); err == nil {
		t.Fatal("self-signed server accepted without its CA")
	}
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err := get(t, p, ClientOptions{Timeout: 5 * time.Second, RootCAPEM: caPEM}, srv.URL); err != nil {
		t.Fatalf("with the server's CA: %v", err)
	}
	if _, err := p.Client(ClientOptions{RootCAPEM: "not a certificate"}); err == nil {
		t.Fatal("invalid CA PEM accepted")
	}
}
