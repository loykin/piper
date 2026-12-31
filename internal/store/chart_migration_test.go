package store_test

import (
	"path/filepath"
	"testing"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/storetest"
)

func TestExperimentPageMigration(t *testing.T) {
	storetest.ExperimentPageMigration(t, store.DBConfig{Path: filepath.Join(t.TempDir(), "execution.db")})
}
