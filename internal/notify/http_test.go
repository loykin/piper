package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/outbound"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSlackAndWebhookPayloads(t *testing.T) {
	var bodies []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
	})}
	for _, tc := range []struct {
		kind string
		data map[string]string
	}{{"slack", map[string]string{"webhook_url": "https://hooks.slack.com/services/test"}}, {"webhook", map[string]string{"url": "https://example.com/hook", "header_Authorization": "Bearer secret"}}} {
		n, err := (&Opener{client: client}).Open(tc.kind, tc.data)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.Send(context.Background(), Message{Title: "Title", Body: "Body", Fields: map[string]any{"status": "failed"}}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(bodies[0], `"text":"Title\nBody"`) {
		t.Fatalf("slack body=%s", bodies[0])
	}
	if !strings.Contains(bodies[1], `"fields":{"status":"failed"}`) {
		t.Fatalf("webhook body=%s", bodies[1])
	}
}

func TestOpenRejectsSSRFAndInsecureURLs(t *testing.T) {
	opener, err := NewOpener(outbound.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://example.com/hook", "https://127.0.0.1/hook", "https://[::1]/hook", "https://localhost/hook", "https://api.localhost/hook", "https://user:pass@example.com/hook"} {
		if _, err := opener.Open("webhook", map[string]string{"url": raw}); err == nil {
			t.Fatalf("accepted unsafe URL %q", raw)
		}
	}
}

// A webhook on the installation's own network is refused by default, with
// an error naming the config key that allows it, and delivered once the
// outbound policy trusts its address.
func TestOpenPrivateWebhookFollowsOutboundPolicy(t *testing.T) {
	received := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	data := map[string]string{"url": srv.URL + "/hook"}

	strict, err := NewOpener(outbound.Policy{AllowHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strict.Open("webhook", data); err == nil || !strings.Contains(err.Error(), "outbound.trusted_cidrs") {
		t.Fatalf("private webhook: err = %v, want a refusal naming outbound.trusted_cidrs", err)
	}

	trusting, err := NewOpener(outbound.Policy{AllowHTTP: true, TrustedCIDRs: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}
	n, err := trusting.Open("webhook", data)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Send(context.Background(), Message{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	<-received
}
