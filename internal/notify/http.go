package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxResponseBytes = 32 << 10

type httpNotifier struct {
	kind    string
	url     string
	headers map[string]string
	client  *http.Client
}

func (o *Opener) newHTTPNotifier(kind, rawURL string, headers map[string]string) (Notifier, error) {
	if err := o.policy.CheckURL(rawURL); err != nil {
		return nil, err
	}
	return &httpNotifier{kind: kind, url: strings.TrimSpace(rawURL), headers: headers, client: o.client}, nil
}

func (n *httpNotifier) Send(ctx context.Context, msg Message) error {
	var payload any = msg
	if n.kind == "slack" {
		text := strings.TrimSpace(msg.Title + "\n" + msg.Body)
		payload = map[string]any{"text": text}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for key, value := range n.headers {
		if !validHeaderName(key) {
			return fmt.Errorf("invalid webhook header name %q", key)
		}
		req.Header.Set(key, value)
	}
	resp, err := n.client.Do(req)
	if err != nil {
		if urlErr, ok := err.(*url.Error); ok {
			return fmt.Errorf("notification request failed: %v", urlErr.Err)
		}
		return fmt.Errorf("notification request failed: %v", err)
	}
	defer resp.Body.Close()
	response, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("notification endpoint returned %s: %s", resp.Status, strings.TrimSpace(string(response)))
	}
	return nil
}

func validHeaderName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || strings.EqualFold(name, "host") || strings.EqualFold(name, "content-length") {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
			return false
		}
	}
	return true
}
