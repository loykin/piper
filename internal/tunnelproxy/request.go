package tunnelproxy

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/loykin/piper/internal/security"
)

// StripPiperCredentials removes every credential Piper itself accepts from a
// request about to leave Piper for a workload (notebook, serving, viewer) or a
// Member: the "Authorization" header and Piper's session cookies
// (security.AccessCookie, security.RefreshCookie). Piper reads no token from the query
// string, so the query is left alone. Every other header and cookie, including
// the workload's own (Jupyter's _xsrf, username-*), is kept byte for byte. A
// Cookie header left with no cookies is removed.
//
// ServeReverseProxy and ServeHTTP call it on every request before the policy
// runs, so no proxy or relay can forward a Piper credential.
func StripPiperCredentials(h http.Header) {
	h.Del("Authorization")
	lines := h.Values("Cookie")
	if len(lines) == 0 {
		return
	}
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		var pairs []string
		for _, pair := range strings.Split(line, ";") {
			pair = strings.TrimSpace(pair)
			if pair == "" {
				continue
			}
			name, _, _ := strings.Cut(pair, "=")
			name = strings.TrimSpace(name)
			if name == security.AccessCookie || name == security.RefreshCookie {
				continue
			}
			pairs = append(pairs, pair)
		}
		if len(pairs) > 0 {
			kept = append(kept, strings.Join(pairs, "; "))
		}
	}
	h.Del("Cookie")
	for _, line := range kept {
		h.Add("Cookie", line)
	}
}

// SetForwardedHeaders applies the browser-visible host/scheme to an upstream
// request and removes Origin so the upstream app keeps the proxy host.
func SetForwardedHeaders(req *http.Request, host, scheme string) {
	if req == nil {
		return
	}
	req.Header.Set("X-Forwarded-Host", host)
	req.Header.Set("X-Forwarded-Proto", scheme)
	req.Header.Del("Origin")
}

// InjectQueryParam sets a query parameter on every upstream request and
// returns the updated query string. It used to skip the parameter whenever any
// "username-*" cookie was present, but that cookie can belong to another
// Jupyter on the same host (the name carries host and port, the check only a
// prefix), and skipping left the user on Jupyter's own login page.
func InjectQueryParam(req *http.Request, key, value string) string {
	if req == nil {
		return ""
	}
	rawQuery := req.URL.RawQuery
	if value == "" {
		return rawQuery
	}
	values, _ := url.ParseQuery(rawQuery)
	if values == nil {
		values = url.Values{}
	}
	values.Set(key, value)
	return values.Encode()
}

// RequestScheme reports the external scheme for a request.
func RequestScheme(r *http.Request) string {
	if r != nil && r.TLS != nil {
		return "https"
	}
	return "http"
}

// EnsureLeadingSlash normalizes a path so it always starts with "/".
func EnsureLeadingSlash(path string) string {
	if path == "" || !strings.HasPrefix(path, "/") {
		return "/" + path
	}
	return path
}

// JoinPathPrefix joins a base prefix with a sub-path while preserving a single
// slash boundary.
func JoinPathPrefix(prefix, subPath string) string {
	return strings.TrimRight(prefix, "/") + EnsureLeadingSlash(subPath)
}
