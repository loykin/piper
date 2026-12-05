package repotest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/upload"
)

// UploadSuite proves the uploads table contract
// (docs/design/project-isolation.md §2.1): a name is unique per project
// (ErrNameTaken, also across ids), another project may reuse it, a missing
// name reads as (nil, nil), and a project delete cascades its rows.
func UploadSuite(t *testing.T, projects project.Repository, uploads upload.Repository) {
	t.Helper()
	ctx := context.Background()
	projectA := "upload-a-" + uuid.NewString()[:8]
	projectB := "upload-b-" + uuid.NewString()[:8]
	for _, id := range []string{projectA, projectB} {
		if err := projects.Create(ctx, &project.Project{ID: id, Name: id}); err != nil {
			t.Fatalf("Create project %s: %v", id, err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	first := &upload.Upload{ProjectID: projectA, ID: "id-1", Name: "resnet50", FileCount: 2, SizeBytes: 1 << 33, CreatedBy: "alice", CreatedAt: now}
	if err := uploads.Create(ctx, first); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := uploads.GetByName(ctx, projectA, "resnet50")
	if err != nil || got == nil || got.ID != "id-1" || got.FileCount != 2 || got.SizeBytes != 1<<33 || got.CreatedBy != "alice" || !got.CreatedAt.Equal(now) {
		t.Fatalf("GetByName = %+v, %v", got, err)
	}
	if got, err := uploads.GetByName(ctx, projectA, "missing"); err != nil || got != nil {
		t.Fatalf("GetByName(missing) = %+v, %v; want nil, nil", got, err)
	}
	if got, err := uploads.GetByName(ctx, projectB, "resnet50"); err != nil || got != nil {
		t.Fatalf("GetByName in another project = %+v, %v; want nil, nil", got, err)
	}

	again := &upload.Upload{ProjectID: projectA, ID: "id-2", Name: "resnet50", CreatedAt: now}
	if err := uploads.Create(ctx, again); !errors.Is(err, upload.ErrNameTaken) {
		t.Fatalf("Create with a taken name = %v, want ErrNameTaken", err)
	}
	if err := uploads.Create(ctx, &upload.Upload{ProjectID: projectB, ID: "id-1", Name: "resnet50", CreatedAt: now}); err != nil {
		t.Fatalf("Create the same name in another project: %v", err)
	}
	if err := uploads.Create(ctx, &upload.Upload{ProjectID: projectA, ID: "id-3", Name: "bert", CreatedAt: now}); err != nil {
		t.Fatalf("Create second upload: %v", err)
	}

	list, err := uploads.List(ctx, projectA, 0, 0)
	if err != nil || len(list) != 2 || list[0].Name != "bert" || list[1].Name != "resnet50" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	page, err := uploads.List(ctx, projectA, 1, 1)
	if err != nil || len(page) != 1 || page[0].Name != "resnet50" {
		t.Fatalf("List page = %+v, %v", page, err)
	}
	if n, err := uploads.Count(ctx, projectA); err != nil || n != 2 {
		t.Fatalf("Count = %d, %v", n, err)
	}

	if err := uploads.Delete(ctx, projectA, "id-3"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got, err := uploads.GetByName(ctx, projectA, "bert"); err != nil || got != nil {
		t.Fatalf("GetByName after Delete = %+v, %v", got, err)
	}

	if err := projects.Delete(ctx, projectA); err != nil {
		t.Fatalf("Delete project: %v", err)
	}
	if list, err := uploads.List(ctx, projectA, 0, 0); err != nil || len(list) != 0 {
		t.Fatalf("List after project delete = %+v, %v; want empty", list, err)
	}
	if got, err := uploads.GetByName(ctx, projectB, "resnet50"); err != nil || got == nil {
		t.Fatalf("other project's upload after project delete = %+v, %v", got, err)
	}
}
