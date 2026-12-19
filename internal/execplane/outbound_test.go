package execplane

import (
	"context"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/outbound"
)

// cfg.Outbound reaches the credential store: a webhook on a private address
// is refused by default, naming the config key that allows it, and accepted
// when the installation trusts the address.
func TestOutboundPolicyGovernsWebhookCredentials(t *testing.T) {
	req := credential.CreateRequest{Name: "ops", Kind: credential.KindWebhook, Data: map[string]string{"url": "https://10.1.2.3/hook"}}
	for _, tc := range []struct {
		name    string
		policy  outbound.Policy
		wantErr string
	}{
		{name: "default", wantErr: "outbound.trusted_cidrs"},
		{name: "trusted", policy: outbound.Policy{TrustedCIDRs: []string{"10.1.0.0/16"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestPiper(t, Config{OutputDir: t.TempDir(), Outbound: tc.policy})
			ctx := context.Background()
			if err := p.seedProject(ctx, "outbound-project"); err != nil {
				t.Fatal(err)
			}
			_, err := p.credentials.Create(ctx, "outbound-project", req)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Create: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Create error = %v, want one naming %s", err, tc.wantErr)
			}
		})
	}
}
