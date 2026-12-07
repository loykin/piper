package repotest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/loykin/piper/internal/project"
)

// ProjectCreatedAtSuite proves the execution plane's projects.created_at
// reads back identically every time, at whatever precision the driver stores
// it: internal/access derives project tokens from it (RFC 3339 UTC with
// nanoseconds), so the value read when a token is issued must equal the
// value read when it is verified. A repeated Create keeps it.
func ProjectCreatedAtSuite(t *testing.T, projects project.ExecutionRepository) {
	t.Helper()
	ctx := context.Background()
	id := "created-at-" + uuid.NewString()[:8]
	// Create stamps time.Now().UTC() with nanoseconds; the stored value may
	// lose precision (PostgreSQL rounds to microseconds), but every read
	// must agree.
	before := time.Now().UTC().Add(-time.Second)
	if err := projects.Create(ctx, id); err != nil {
		t.Fatalf("Create: %v", err)
	}
	format := func(p *project.ExecutionProject) string { return p.CreatedAt.UTC().Format(time.RFC3339Nano) }
	first, err := projects.Get(ctx, id)
	if err != nil || first == nil {
		t.Fatalf("Get = %+v, %v", first, err)
	}
	if first.CreatedAt.Before(before) {
		t.Fatalf("created_at = %s, want a current time", format(first))
	}
	if err := projects.Create(ctx, id); err != nil {
		t.Fatalf("repeated Create: %v", err)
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
