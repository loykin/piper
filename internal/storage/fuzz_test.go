package storage_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/storage"
)

// FuzzLocalStoreIsAnObjectStore deletes one of two files of a project and
// expects the local store to be left with what a store of plain strings is:
// no file taken for another, none of another project touched.
//
//	go test ./internal/storage -run '^$' -fuzz FuzzLocalStoreIsAnObjectStore -fuzztime 1m
func FuzzLocalStoreIsAnObjectStore(f *testing.F) {
	f.Add("runs/p/r1/model", "runs/p/r10/model")
	f.Add("uploads/a/x", "uploads/a/y")
	f.Add("a/b", "a")
	f.Add("model ", "model")
	f.Add(`x\..\..\other\keep`, "x")
	f.Add(`..\other\keep`, `..\p\a`)
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a)+len(b) > 200 || !plainName(a) || !plainName(b) {
			t.Skip()
		}
		keyA, errA := objectkey.File("p", a)
		keyB, errB := objectkey.File("p", b)
		if errA != nil || errB != nil || strings.HasSuffix(a, "/") || strings.HasSuffix(b, "/") {
			t.Skip()
		}
		local, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		left := func(s storage.Store) ([]string, error) {
			for _, key := range []string{objectkey.Project("other") + "keep", keyA, keyB} {
				if err := s.Put(ctx, key, strings.NewReader(key), int64(len(key))); err != nil {
					return nil, err
				}
			}
			if _, err := storage.DeletePath(ctx, s, keyA); err != nil {
				return nil, err
			}
			objs, err := s.List(ctx, objectkey.Projects(), "")
			var keys []string
			for _, o := range objs {
				keys = append(keys, o.Key)
			}
			slices.Sort(keys)
			return keys, err
		}
		want, err := left(storage.NewMemStore())
		if err != nil {
			t.Fatal(err)
		}
		got, err := left(local)
		if err != nil {
			t.Skip() // a disk refuses some names, such as a file and a folder of one name
		}
		if !slices.Equal(got, want) {
			t.Errorf("deleted %q beside %q: left %q, want %q", a, b, got, want)
		}
	})
}

// plainName leaves out what some file systems take for the same name: letters
// of either case and the ways to write an accent.
func plainName(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' || r >= 'A' && r <= 'Z' })
}
