package store_test

import (
	"path/filepath"
	"testing"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/storetest"
)

func TestChartMetricsMigration(t *testing.T) {
	storetest.ChartMetricsMigration(t, store.DBConfig{Path: filepath.Join(t.TempDir(), "execution.db")})
}
