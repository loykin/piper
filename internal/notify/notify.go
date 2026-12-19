// Package notify provides bounded-time delivery to configured notification
// endpoints. Secret configuration is passed as structured data and is never
// encoded back into a URL for logging or transport selection.
package notify

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/loykin/piper/internal/outbound"
)

type Message struct {
	Title  string         `json:"title"`
	Body   string         `json:"body"`
	Fields map[string]any `json:"fields,omitempty"`
}

type Notifier interface {
	Send(context.Context, Message) error
}

// Opener opens notifiers whose destinations the installation's outbound
// policy allows; every delivery goes through one client built from it.
type Opener struct {
	policy outbound.Policy
	client *http.Client
}

// NewOpener returns an Opener bound to policy.
func NewOpener(policy outbound.Policy) (*Opener, error) {
	client, err := policy.Client(outbound.ClientOptions{Timeout: 10 * time.Second, ResponseHeaderTimeout: 5 * time.Second})
	if err != nil {
		return nil, err
	}
	return &Opener{policy: policy, client: client}, nil
}

// Open returns the notifier for a slack or webhook credential's data.
func (o *Opener) Open(kind string, data map[string]string) (Notifier, error) {
	switch kind {
	case "slack":
		return o.newHTTPNotifier("slack", data["webhook_url"], nil)
	case "webhook":
		headers := make(map[string]string)
		for key, value := range data {
			if name, ok := strings.CutPrefix(key, "header_"); ok && name != "" {
				headers[name] = value
			}
		}
		return o.newHTTPNotifier("webhook", data["url"], headers)
	default:
		return nil, fmt.Errorf("unsupported notification kind %q", kind)
	}
}
