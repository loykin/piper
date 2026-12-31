package storetest

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/tensorboard"
)

// Holds checks which runs and models of a project are in use.
func Holds(t *testing.T, repos *execstore.Repos) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, p := range []string{"holds-a", "holds-b"} {
		if err := repos.Project.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []serving.Service{
		{ProjectID: "holds-a", Name: "live", RunID: "served", Artifact: "train/model", Status: serving.StatusRunning},
		{ProjectID: "holds-a", Name: "off", RunID: "stopped", Artifact: "train/model", Status: serving.StatusStopped},
		{ProjectID: "holds-a", Name: "up", Artifact: "upload:resnet", Status: serving.StatusStopped},
		{ProjectID: "holds-b", Name: "live", RunID: "of-b", Artifact: "upload:of-b", Status: serving.StatusRunning},
	} {
		s.YAML, s.CreatedAt, s.UpdatedAt = "x", now, now
		if err := repos.Serving.Create(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	if err := repos.TensorBoard.Create(ctx, &tensorboard.TensorBoard{ProjectID: "holds-a", Name: "tb", RunID: "shown", Status: tensorboard.StatusStopped}); err != nil {
		t.Fatal(err)
	}
	held, err := repos.HeldRuns(ctx, "holds-a")
	if want := map[string]bool{"served": true, "stopped": true, "shown": true}; err != nil || !maps.Equal(held, want) {
		t.Errorf("HeldRuns = %v, %v; want %v", held, err, want)
	}
	for model, want := range map[string]string{"upload:resnet": "up", "upload:of-b": "", "upload:none": ""} {
		if got, err := repos.ServiceWithModel(ctx, "holds-a", model); err != nil || got != want {
			t.Errorf("ServiceWithModel(%s) = %q, %v; want %q", model, got, err, want)
		}
	}
}
