package statsstore_test

import (
	"os"
	"testing"

	"github.com/loykin/piper/internal/statsstore"
	"github.com/loykin/piper/internal/statsstore/statstest"
)

// The store under PIPER_TEST_METRICS_URL is a real server with no metrics, which
// scripts/test-metric-stores.sh starts for each of the supported ones, once for
// Piper to make what it needs and once made as the guide tells.
func TestExternalStoreContract(t *testing.T) {
	url := os.Getenv("PIPER_TEST_METRICS_URL")
	if url == "" {
		t.Skip("PIPER_TEST_METRICS_URL is not set")
	}
	c := statsstore.BackendConfig{URL: url, AutoCreate: os.Getenv("PIPER_TEST_METRICS_AUTO_CREATE") != "false", Login: statsstore.Login{
		Username: os.Getenv("PIPER_TEST_METRICS_USERNAME"), Password: os.Getenv("PIPER_TEST_METRICS_PASSWORD"), Token: os.Getenv("PIPER_TEST_METRICS_TOKEN")}}
	b, err := statsstore.OpenBackend(c)
	if err != nil {
		t.Fatal(err)
	}
	statstest.Contract(t, b)
	if _, err = statsstore.OpenBackend(c); err != nil {
		t.Errorf("opened again: %v", err)
	}
}
