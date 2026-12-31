package store_test

import (
	"testing"

	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/store/storetest"
)

func TestDeletion_SQLite(t *testing.T) {
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	storetest.Deletion(t, repos)
}
