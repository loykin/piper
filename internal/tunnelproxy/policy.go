package tunnelproxy

import (
	"net/http"
	"net/url"
	"strings"
)

// PolicyFunc is a convenience implementation for composing request/response
// rewrite hooks without defining a new struct for every backend.
type PolicyFunc struct {
	OnRequest  func(*http.Request) error
	OnResponse func(*http.Response) error
}

func (p PolicyFunc) RewriteRequest(req *http.Request) error {
	if p.OnRequest != nil {
		return p.OnRequest(req)
	}
	return nil
}

func (p PolicyFunc) RewriteResponse(resp *http.Response) error {
	if p.OnResponse != nil {
		return p.OnResponse(resp)
	}
	return nil
}

// RewriteLocationPrefix rewrites an upstream Location header so it stays on the
// current proxy prefix. Query parameters matching stripKeys are removed.
func RewriteLocationPrefix(resp *http.Response, proxyPrefix string, stripKeys ...string) error {
	loc := resp.Header.Get("Location")
	if loc == "" {
		return nil
	}
	u, err := url.Parse(loc)
	if err != nil {
		return nil
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	// Match on a path-segment boundary: a bare HasPrefix would also treat
	// "/proxy-evil/..." as being under proxyPrefix "/proxy" and leave an
	// out-of-scope redirect untouched.
	prefix := strings.TrimRight(proxyPrefix, "/")
	if path == prefix || strings.HasPrefix(path, prefix+"/") {
		resp.Header.Set("Location", pathWithQuery(path, stripQueryKeys(u.RawQuery, stripKeys...)))
		return nil
	}
	resp.Header.Set("Location", pathWithQuery(strings.TrimRight(proxyPrefix, "/")+path, stripQueryKeys(u.RawQuery, stripKeys...)))
	return nil
}

func pathWithQuery(path, query string) string {
	if query == "" {
		return path
	}
	return path + "?" + query
}

func stripQueryKeys(rawQuery string, keys ...string) string {
	if rawQuery == "" {
		return ""
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return ""
	}
	for _, key := range keys {
		values.Del(key)
	}
	return values.Encode()
}
