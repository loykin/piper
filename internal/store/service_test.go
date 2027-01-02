package store_test

import (
	"path/filepath"
	"testing"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/repotest"
	"github.com/loykin/piper/internal/store/storetest"
)

func TestServices(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	repotest.ServiceSuite(t, repos)
}

func TestServiceMigration(t *testing.T) {
	storetest.ServiceMigration(t, store.DBConfig{Path: filepath.Join(t.TempDir(), "execution.db")})
}
