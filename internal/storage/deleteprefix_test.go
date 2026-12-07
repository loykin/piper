package storage_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/storage"
)

// countingStore records the size of each Delete call.
type countingStore struct {
	*storage.MemStore
	batches []int
}

func (c *countingStore) Delete(ctx context.Context, keys ...string) error {
	c.batches = append(c.batches, len(keys))
	return c.MemStore.Delete(ctx, keys...)
}

func TestDeletePrefixRemovesOnlyThePrefixInBatches(t *testing.T) {
	ctx := context.Background()
	st := &countingStore{MemStore: storage.NewMemStore()}
	for i := range 1500 {
		key := fmt.Sprintf("projects/a/runs/r/s/x/%04d", i)
		if err := st.Put(ctx, key, strings.NewReader("v"), 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Put(ctx, "projects/ab/keep", strings.NewReader("v"), 1); err != nil {
		t.Fatal(err)
	}
	if err := storage.DeletePrefix(ctx, st, "projects/a/"); err != nil {
		t.Fatalf("DeletePrefix: %v", err)
	}
	left, err := st.List(ctx, "projects/", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Key != "projects/ab/keep" {
		t.Fatalf("left = %+v, want only projects/ab/keep", left)
	}
	if len(st.batches) != 2 || st.batches[0] != 1000 || st.batches[1] != 500 {
		t.Fatalf("batches = %v, want [1000 500]", st.batches)
	}
	if err := storage.DeletePrefix(ctx, st, "projects/none/"); err != nil {
		t.Fatalf("DeletePrefix(empty) = %v", err)
	}
}
