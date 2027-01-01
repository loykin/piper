package statsstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Login is how an external backend knows Piper: a token, or a name and a
// password. A token with a space in it is the whole Authorization header, such
// as "ApiKey …" of Elasticsearch.
type Login struct {
	Username, Password, Token string
}

// statusError is an answer of a backend that is no success.
type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("statistics backend returned HTTP %d: %s", e.code, e.body)
}

type httpBackend struct {
	base        *url.URL
	client      *http.Client
	login       Login
	tokenScheme string
}

func newHTTPBackend(rawURL string, login Login) (*httpBackend, *url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, nil, fmt.Errorf("invalid statistics backend URL")
	}
	if u.User != nil {
		return nil, nil, fmt.Errorf("statistics backend URL must not contain a password")
	}
	transportScheme := "http"
	if strings.HasSuffix(u.Scheme, "+https") || u.Scheme == "https" {
		transportScheme = "https"
	}
	base := *u
	base.Scheme = transportScheme
	base.RawQuery = ""
	base.Fragment = ""
	return &httpBackend{base: &base, client: &http.Client{Timeout: 15 * time.Second}, login: login, tokenScheme: "Bearer"}, u, nil
}

func (h *httpBackend) request(ctx context.Context, method, path string, query url.Values, body []byte, contentType string) ([]byte, error) {
	u := *h.base
	u.Path = strings.TrimRight(h.base.Path, "/") + "/" + strings.TrimLeft(path, "/")
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token := h.login.Token; token != "" {
		if strings.Contains(token, " ") {
			req.Header.Set("Authorization", token)
		} else {
			req.Header.Set("Authorization", h.tokenScheme+" "+token)
		}
	} else if h.login.Username != "" {
		req.SetBasicAuth(h.login.Username, h.login.Password)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, errors.Join(ErrBackendUnavailable, err)
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.Join(ErrBackendUnavailable, &statusError{code: resp.StatusCode, body: strings.TrimSpace(string(data))})
	}
	return data, nil
}

func jsonBody(value any) ([]byte, error) { return json.Marshal(value) }
