package statsstore_test

import (
	"os"
	"testing"
	"time"

	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/statsstore/statstest"
)

// The store under PIPER_TEST_METRICS_URL is a real server, which
// scripts/test-metric-stores.sh starts for each of the supported ones. It is
// opened as it is configured: once without and once with its retention, each
// with a name of its own, as nothing may be there before.
func TestExternalStoreContract(t *testing.T) {
	c := statsstore.BackendConfig{
		Login:     statsstore.Login{Username: os.Getenv("PIPER_TEST_METRICS_USERNAME"), Password: os.Getenv("PIPER_TEST_METRICS_PASSWORD"), Token: os.Getenv("PIPER_TEST_METRICS_TOKEN")},
		Retention: 2 * time.Hour,
	}
	for name, env := range map[string]string{"plain": "PIPER_TEST_METRICS_URL", "retention": "PIPER_TEST_METRICS_RETENTION_URL"} {
		t.Run(name, func(t *testing.T) {
			if c.URL = os.Getenv(env); c.URL == "" {
				t.Skipf("%s is not set", env)
			}
			c.ManageRetention = name == "retention"
			b, err := statsstore.OpenBackend(c)
			if err != nil {
				t.Fatal(err)
			}
			statstest.Contract(t, b)
			if _, err = statsstore.OpenBackend(c); err != nil {
				t.Errorf("opened again: %v", err)
			}
		})
	}
}
