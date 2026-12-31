package execplane

import (
	"context"
	"net/url"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/settings"
)

// describeTimeout bounds what each part is asked, so that a store that does not
// answer holds neither the page nor the answer of the database.
const describeTimeout = 5 * time.Second

// Describe is the body of GET /system/settings: what this execution plane was
// configured with, and what each of its parts says about itself.
func (p *App) Describe(ctx context.Context) settings.Sheet {
	out := p.cfg.Settings.Clone()

	storeCtx, cancel := context.WithTimeout(ctx, describeTimeout)
	defer cancel()
	health := p.storeHealth(storeCtx)
	out.Add(settings.ArtifactStore, p.store.Describe(storeCtx)...).Health = &health

	ctx, cancel = context.WithTimeout(ctx, describeTimeout)
	defer cancel()

	items, state := p.stats.Describe()
	out.Add(settings.Metrics, items...).Health = &state

	items, database := p.repos.Describe(ctx)
	out.Add(settings.Database, items...).Health = &database

	items, last := p.retention.Describe()
	out.Add(settings.OldData, append(items, p.runDeleter.Describe(ctx)...)...).Health = &last
	return out
}

// storeHealth lists the projects root, one level, so that the cost does not grow
// with what the store holds.
func (p *App) storeHealth(ctx context.Context) settings.Health {
	if _, err := p.store.List(ctx, objectkey.Projects(), "/"); err != nil {
		return settings.Health{State: settings.Unreachable, Message: redact.Values(err.Error(), storageSecrets(p.storageURL, p.cfg.Storage.Token))}
	}
	return settings.Health{State: settings.Healthy}
}

// storageSecrets lists the secret values a storage URL and token carry, so
// an error message that echoes them can be redacted.
func storageSecrets(rawURL, token string) []string {
	secrets := []string{token}
	u, err := url.Parse(rawURL)
	if err != nil {
		return secrets
	}
	if pw, ok := u.User.Password(); ok {
		secrets = append(secrets, pw)
	}
	q := u.Query()
	for _, key := range []string{"accessKey", "secretKey", "sessionToken"} {
		secrets = append(secrets, q.Get(key))
	}
	return secrets
}
