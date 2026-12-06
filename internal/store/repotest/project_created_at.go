package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/loykin/piper/pkg/project"
)

// ProjectCreatedAtSuite proves projects.created_at reads back identically
// every time, at whatever precision the driver stores it: internal/access
// derives project tokens from it (RFC 3339 UTC with nanoseconds), so the
// value read when a token is issued must equal the value read when it is
// verified.
func ProjectCreatedAtSuite(t *testing.T, projects project.Repository) {
	t.Helper()
	ctx := context.Background()
	id := "created-at-" + uuid.NewString()[:8]
	// Nanoseconds, as Create's own time.Now().UTC() has: the stored value
	// may lose precision (PostgreSQL rounds to microseconds), but every read
	// must agree.
	created := time.Date(2026, 12, 5, 10, 11, 12, 123456789, time.UTC)
	if err := projects.Create(ctx, &project.Project{ID: id, Name: id, CreatedAt: created}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	format := func(p *project.Project) string { return p.CreatedAt.UTC().Format(time.RFC3339Nano) }
	first, err := projects.Get(ctx, id)
	if err != nil || first == nil {
		t.Fatalf("Get = %+v, %v", first, err)
	}
	if !first.CreatedAt.Equal(created) && !first.CreatedAt.Equal(created.Round(time.Microsecond)) {
		t.Fatalf("created_at = %s, want %s at least to the microsecond", format(first), created.UTC().Format(time.RFC3339Nano))
	}
	second, err := projects.Get(ctx, id)
	if err != nil || second == nil || format(second) != format(first) {
		t.Fatalf("second Get created_at = %v, want %s (%v)", second, format(first), err)
	}
	all, err := projects.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, p := range all {
		if p.ID == id && format(p) != format(first) {
			t.Fatalf("List created_at = %s, want %s", format(p), format(first))
		}
	}
}
