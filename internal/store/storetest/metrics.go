package storetest

import (
	"testing"

	"github.com/loykin/piper/internal/statsstore/statstest"
	"github.com/loykin/piper/internal/store/execstore"
)

// Metrics checks the metric store of the database against what all of them do.
func Metrics(t *testing.T, repos *execstore.Repos) {
	t.Helper()
	for _, id := range statstest.Projects {
		project(t, repos, id)
	}
	statstest.Contract(t, repos.Stats)
}
