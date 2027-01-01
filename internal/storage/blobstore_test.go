package storage_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/loykin/piper/internal/settings"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/testutil"
)

// runStoreTests runs the common Store contract tests against any implementation.
func runStoreTests(t *testing.T, st storage.Store) {
	t.Helper()
	ctx := context.Background()

	t.Run("describe", func(t *testing.T) {
		if items := st.Describe(ctx); len(items) == 0 || items[0].Label != "Kind" {
			t.Errorf("the store does not say what it is: %+v", items)
		}
	})

	// Get on missing key → ErrNotFound
	t.Run("get_missing", func(t *testing.T) {
		_, err := st.Get(ctx, "no/such/key")
		if err != storage.ErrNotFound {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	// Put then Get round-trips content
	t.Run("put_get", func(t *testing.T) {
		want := "hello storage"
		if err := st.Put(ctx, "a/b.txt", strings.NewReader(want), int64(len(want))); err != nil {
			t.Fatal(err)
		}
		rc, err := st.Get(ctx, "a/b.txt")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rc.Close() }()
		got, _ := io.ReadAll(rc)
		if string(got) != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	// List returns keys under prefix
	t.Run("list", func(t *testing.T) {
		_ = st.Put(ctx, "prefix/x.txt", strings.NewReader("x"), 1)
		_ = st.Put(ctx, "prefix/y.txt", strings.NewReader("y"), 1)
		_ = st.Put(ctx, "other/z.txt", strings.NewReader("z"), 1)

		objs, err := st.List(ctx, "prefix/", "")
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, o := range objs {
			keys = append(keys, o.Key)
		}
		sort.Strings(keys)
		if len(keys) < 2 {
			t.Fatalf("expected at least 2 keys under prefix/, got %v", keys)
		}
		for _, k := range keys {
			if !strings.HasPrefix(k, "prefix/") {
				t.Errorf("unexpected key %q outside prefix", k)
			}
		}
	})

	// A prefix is a string: it may end inside a name, at any depth.
	t.Run("list_prefix_inside_a_name", func(t *testing.T) {
		for _, key := range []string{"names/iris-1/a", "names/iris-2/b/c", "names/iris.txt", "names/wine-1/iris-3"} {
			if err := st.Put(ctx, key, strings.NewReader("x"), 1); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct{ prefix, delimiter, want string }{
			{"names/iris-", "/", "names/iris-1/ names/iris-2/"},
			{"names/iris", "/", "names/iris-1/ names/iris-2/ names/iris.txt"},
			{"names/iris-", "", "names/iris-1/a names/iris-2/b/c"},
			{"names/none", "/", ""},
		} {
			objs, err := st.List(ctx, tc.prefix, tc.delimiter)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, o := range objs {
				keys = append(keys, o.Key)
			}
			sort.Strings(keys)
			if got := strings.Join(keys, " "); got != tc.want {
				t.Errorf("List(%q, %q) = %q, want %q", tc.prefix, tc.delimiter, got, tc.want)
			}
		}
	})

	// A body of any size round-trips, also one that cannot be read twice and
	// one of unknown length, as /store relays them. 40 MiB is several parts of
	// an S3 upload.
	t.Run("large", func(t *testing.T) {
		big := make([]byte, 40<<20+123)
		for i := range big {
			big[i] = byte(i >> 12)
		}
		for name, put := range map[string]struct {
			body io.Reader
			size int64
		}{
			"large/file":    {bytes.NewReader(big), int64(len(big))},
			"large/stream":  {io.MultiReader(bytes.NewReader(big)), int64(len(big))},
			"large/unknown": {io.MultiReader(bytes.NewReader(big)), -1},
		} {
			if err := st.Put(ctx, name, put.body, put.size); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			rc, err := st.Get(ctx, name)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil || !bytes.Equal(got, big) {
				t.Errorf("%s: read back %d bytes, want the %d written (err %v)", name, len(got), len(big), err)
			}
		}
	})

	// A body that breaks off leaves no object behind that looks whole.
	t.Run("broken_body", func(t *testing.T) {
		if _, ok := st.(*storage.S3Store); !ok {
			t.Skip("a file store keeps what it got")
		}
		body := io.MultiReader(bytes.NewReader(make([]byte, 30<<20)), iotest.ErrReader(io.ErrUnexpectedEOF))
		if err := st.Put(ctx, "broken/file", body, 60<<20); err == nil {
			t.Fatal("a broken upload succeeded")
		}
		if _, err := st.Get(ctx, "broken/file"); err != storage.ErrNotFound {
			t.Fatalf("Get after a broken upload = %v, want ErrNotFound", err)
		}
	})

	t.Run("names", func(t *testing.T) {
		keys := []string{"odd/a+b%c.txt", "odd/report#1.txt", "odd/\ud55c\uae00 \uc774\ub984 (1).txt"}
		for _, key := range keys {
			if err := st.Put(ctx, key, strings.NewReader(key), int64(len(key))); err != nil {
				t.Fatal(err)
			}
		}
		objs, err := st.List(ctx, "odd/", "")
		if err != nil {
			t.Fatal(err)
		}
		var listed []string
		for _, o := range objs {
			listed = append(listed, o.Key)
		}
		sort.Strings(listed)
		if strings.Join(listed, "|") != strings.Join(keys, "|") {
			t.Fatalf("listed %q, want %q", listed, keys)
		}
		if err := st.Delete(ctx, keys...); err != nil {
			t.Fatal(err)
		}
		if objs, err := st.List(ctx, "odd/", ""); err != nil || len(objs) != 0 {
			t.Fatalf("left after delete: %v (err %v)", objs, err)
		}
	})

	// S3 lists and deletes at most 1000 keys a request.
	t.Run("many", func(t *testing.T) {
		const n = 1005
		var wg sync.WaitGroup
		slots := make(chan struct{}, 16)
		for i := range n {
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				if err := st.Put(ctx, fmt.Sprintf("many/%04d", i), strings.NewReader("x"), 1); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		objs, err := st.List(ctx, "many/", "")
		if err != nil || len(objs) != n {
			t.Fatalf("listed %d of %d (err %v)", len(objs), n, err)
		}
		if err := storage.DeletePrefix(ctx, st, "many/"); err != nil {
			t.Fatal(err)
		}
		if objs, err := st.List(ctx, "many/", ""); err != nil || len(objs) != 0 {
			t.Fatalf("%d left after delete (err %v)", len(objs), err)
		}
	})

	// Delete removes the key
	t.Run("delete", func(t *testing.T) {
		key := "del/me.txt"
		_ = st.Put(ctx, key, strings.NewReader("bye"), 3)
		if err := st.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		_, err := st.Get(ctx, key)
		if err != storage.ErrNotFound {
			t.Fatalf("expected ErrNotFound after Delete, got %v", err)
		}
	})

	// Delete of non-existent key is a no-op
	t.Run("delete_missing", func(t *testing.T) {
		if err := st.Delete(ctx, "ghost/key"); err != nil {
			t.Fatalf("delete missing key should not error: %v", err)
		}
	})
}

// ─── MemStore ────────────────────────────────────────────────────────────────

func TestMemStore(t *testing.T) {
	runStoreTests(t, storage.NewMemStore())
}

func TestMemStore_URL(t *testing.T) {
	ms := storage.NewMemStore()
	if url, ok := ms.URL("any/key"); ok || url != "" {
		t.Errorf("MemStore.URL should return (\"\", false), got (%q, %v)", url, ok)
	}
}

func TestMemStore_Keys(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	_ = ms.Put(ctx, "k1", strings.NewReader("a"), 1)
	_ = ms.Put(ctx, "k2", strings.NewReader("b"), 1)
	keys := ms.Keys()
	sort.Strings(keys)
	if len(keys) != 2 || keys[0] != "k1" || keys[1] != "k2" {
		t.Fatalf("unexpected keys: %v", keys)
	}
}

// ─── S3Store ─────────────────────────────────────────────────────────────────

// Against an in-process fake, or the real server PIPER_S3_E2E_URL names: an
// s3:// URL as storage.url takes it, of an empty bucket whose versioning is
// PIPER_S3_E2E_VERSIONING (Off or On). scripts/test-s3.sh runs it on SeaweedFS.
func TestS3Store(t *testing.T) {
	storeURL := os.Getenv("PIPER_S3_E2E_URL")
	if storeURL == "" {
		srv := testutil.NewIPv4Server(t, gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
		storeURL = "s3://b?s3ForcePathStyle=true&accessKey=a&secretKey=s&endpoint=" + url.QueryEscape(srv.URL)
	}
	st, err := storage.Open(storeURL, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := os.Getenv("PIPER_S3_E2E_VERSIONING"); want != "" && !slices.ContainsFunc(st.Describe(context.Background()), func(item settings.Item) bool {
		return item.Label == "Versioning" && strings.HasPrefix(string(item.Value), want)
	}) {
		t.Errorf("Describe = %v, want versioning %s", st.Describe(context.Background()), want)
	}
	runStoreTests(t, st)
}

// What versioning means for deleted files is told, also when it cannot be read.
func TestS3TellsVersioning(t *testing.T) {
	answer := ""
	srv := testutil.NewIPv4Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if answer == "" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>no</Message></Error>`)
			return
		}
		_, _ = io.WriteString(w, answer)
	}))
	st, err := storage.Open("s3://b?region=eu&s3ForcePathStyle=true&accessKey=a&secretKey=MARK&endpoint="+url.QueryEscape(srv.URL), "")
	if err != nil {
		t.Fatal(err)
	}
	for reply, want := range map[string]string{
		"": "Unknown: the key may not read it (s3:GetBucketVersioning)",
		`<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`:   "On: deleted files stay as older versions until a rule of the bucket removes them",
		`<VersioningConfiguration><Status>Suspended</Status></VersioningConfiguration>`: "Paused: versions made before stay until a rule of the bucket removes them",
		`<VersioningConfiguration></VersioningConfiguration>`:                           "Off",
	} {
		answer = reply
		got := map[string]string{}
		for _, item := range st.Describe(context.Background()) {
			got[item.Label] = string(item.Value)
		}
		if got["Versioning"] != want || got["Bucket"] != "b" || got["Region"] != "eu" || got["Endpoint"] != srv.URL || strings.Contains(fmt.Sprint(got), "MARK") {
			t.Errorf("%s: %v, want versioning %q", reply, got, want)
		}
	}
}

// S3 answers 200 to a delete it did only in part.
func TestS3DeleteReportsRefusedKeys(t *testing.T) {
	srv := testutil.NewIPv4Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<DeleteResult><Error><Key>a/2</Key><Code>AccessDenied</Code><Message>Access Denied</Message></Error></DeleteResult>`)
	}))
	st, err := storage.Open("s3://b?s3ForcePathStyle=true&accessKey=a&secretKey=s&endpoint="+url.QueryEscape(srv.URL), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(context.Background(), "a/1", "a/2"); err == nil || !strings.Contains(err.Error(), "a/2: AccessDenied") {
		t.Fatalf("Delete = %v, want the refused key", err)
	}
}

// ─── LocalStore ──────────────────────────────────────────────────────────────

func TestLocalStore(t *testing.T) {
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runStoreTests(t, st)
}

// Deleting the last object in a "folder" removes the now-empty directory,
// but keeps directories that still hold other objects.
func TestLocalStore_DeletePrunesEmptyFolders(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Put(ctx, "a/b/only.txt", strings.NewReader("x"), 1)
	_ = st.Put(ctx, "a/keep.txt", strings.NewReader("y"), 1)

	if err := st.Delete(ctx, "a/b/only.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "b")); !os.IsNotExist(err) {
		t.Fatalf("empty folder a/b still exists (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "keep.txt")); err != nil {
		t.Fatalf("sibling object removed: %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("store root removed: %v", err)
	}
}

func TestLocalStore_Root(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(dir)
	if st.Root() != abs {
		t.Errorf("Root()=%q, want %q", st.Root(), abs)
	}
}

func TestLocalStore_URL(t *testing.T) {
	st, _ := storage.NewLocal(t.TempDir())
	if _, ok := st.URL("k"); ok {
		t.Error("LocalStore.URL should return false")
	}
}

func TestLocalStore_CreatesDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "deep", "dir")
	st, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(st.Root()); err != nil {
		t.Errorf("directory was not created: %v", err)
	}
}

// A key is checked as a string before the store sees it, so the store must not
// make another one of it.
func TestLocalStoreTakesKeysAsTheyAre(t *testing.T) {
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	keys := []string{"projects/a/model", "projects/a/model ", " projects/a/model", `projects/b/..\a\model`, `projects/b/x\..\..\a\model`}
	for _, key := range keys {
		if err := st.Put(ctx, key, strings.NewReader(key), -1); err != nil {
			t.Fatalf("Put %q: %v", key, err)
		}
	}
	for i := len(keys) - 1; i >= 0; i-- {
		for _, key := range keys[:i+1] {
			rc, err := st.Get(ctx, key)
			if err != nil {
				t.Fatalf("Get %q: %v", key, err)
			}
			body, _ := io.ReadAll(rc)
			_ = rc.Close()
			if string(body) != key {
				t.Errorf("Get %q = %q", key, body)
			}
		}
		if err := st.Delete(ctx, keys[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalStoreRejectsTraversalAndSymlinkEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	st, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, key := range []string{"../escape.txt", "/tmp/escape.txt", "a/../b", "a//b", "a/", "./a", ""} {
		if err := st.Put(ctx, key, strings.NewReader("bad"), 3); err == nil {
			t.Fatalf("Put accepted escaping key %q", key)
		}
	}
	if err := st.Put(ctx, "outside/new.txt", strings.NewReader("bad"), 3); err == nil {
		t.Fatal("Put followed a symlink outside the store")
	}
	if _, err := st.Get(ctx, "outside/secret.txt"); err == nil {
		t.Fatal("Get followed a symlink outside the store")
	}
	if err := st.Delete(ctx, "outside/secret.txt"); err == nil {
		t.Fatal("Delete followed a symlink outside the store")
	}
	if data, err := os.ReadFile(secret); err != nil || string(data) != "secret" {
		t.Fatalf("outside file changed: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("outside file was created: %v", err)
	}
}

// ─── Open factory ────────────────────────────────────────────────────────────

func TestOpen_file_scheme(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.Open("file://"+dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.(*storage.LocalStore); !ok {
		t.Errorf("expected *LocalStore, got %T", st)
	}
}

func TestOpenRefusesAWrongURLWithoutItsKeys(t *testing.T) {
	for _, raw := range []string{
		"ss3://b?secretKey=MARK",
		"s3:///b?accessKey=MARK&secretKey=MARK",
		"s3://my bucket?secretKey=MARK",
		"https://user:MARK/x@host",
		"://broken?secretKey=MARK",
		"MARK",
	} {
		if _, err := storage.Open(raw, ""); err == nil || strings.Contains(err.Error(), "MARK") {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// ─── UploadPath / UploadDir / DownloadDir helpers ────────────────────────────

func TestUploadPath_file(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()

	// write a temp file
	dir := t.TempDir()
	fpath := filepath.Join(dir, "data.txt")
	_ = os.WriteFile(fpath, []byte("content"), 0644)

	if err := storage.UploadPath(ctx, ms, fpath, "run/step/out"); err != nil {
		t.Fatal(err)
	}
	keys := ms.Keys()
	if len(keys) != 1 || keys[0] != "run/step/out/data.txt" {
		t.Fatalf("unexpected keys: %v", keys)
	}
}

func TestUploadPath_directory(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0644)
	sub := filepath.Join(dir, "sub")
	_ = os.MkdirAll(sub, 0755)
	_ = os.WriteFile(filepath.Join(sub, "b.txt"), []byte("b"), 0644)

	if err := storage.UploadPath(ctx, ms, dir, "run/step/out"); err != nil {
		t.Fatal(err)
	}
	keys := ms.Keys()
	sort.Strings(keys)
	want := []string{"run/step/out/a.txt", "run/step/out/sub/b.txt"}
	if len(keys) != len(want) {
		t.Fatalf("got keys %v, want %v", keys, want)
	}
	for i, k := range keys {
		if k != want[i] {
			t.Errorf("keys[%d]=%q, want %q", i, k, want[i])
		}
	}
}

func TestDownloadDir(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	_ = ms.Put(ctx, "prefix/foo.txt", strings.NewReader("foo"), 3)
	_ = ms.Put(ctx, "prefix/sub/bar.txt", strings.NewReader("bar"), 3)

	destDir := t.TempDir()
	if err := storage.DownloadDir(ctx, ms, "prefix/", destDir); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(filepath.Join(destDir, "foo.txt"))
	if string(got) != "foo" {
		t.Errorf("foo.txt: got %q", got)
	}
	got, _ = os.ReadFile(filepath.Join(destDir, "sub", "bar.txt"))
	if string(got) != "bar" {
		t.Errorf("sub/bar.txt: got %q", got)
	}
}

// An artifact prefix without a trailing slash must not pull a sibling
// artifact whose name merely starts with the same string.
func TestDownloadDir_prefix_excludes_sibling_with_shared_string_prefix(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	_ = ms.Put(ctx, "run/step/model/weights.bin", strings.NewReader("mine"), 4)
	_ = ms.Put(ctx, "run/step/model-v2/weights.bin", strings.NewReader("sibling"), 7)
	_ = ms.Put(ctx, "run/step/modelx", strings.NewReader("sibling"), 7)

	destDir := t.TempDir()
	if err := storage.DownloadDir(ctx, ms, "run/step/model", destDir); err != nil {
		t.Fatal(err)
	}
	var got []string
	_ = filepath.Walk(destDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(destDir, path)
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	if len(got) != 1 || got[0] != "weights.bin" {
		t.Fatalf("downloaded %v, want only [weights.bin]", got)
	}
}

func TestDownloadDir_single_object_key(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	_ = ms.Put(ctx, "models/model.pkl", strings.NewReader("m"), 1)
	_ = ms.Put(ctx, "models/model.pkl.bak", strings.NewReader("x"), 1)

	destDir := t.TempDir()
	if err := storage.DownloadDir(ctx, ms, "models/model.pkl", destDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(destDir, "model.pkl")); err != nil {
		t.Fatalf("model.pkl not downloaded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destDir, "model.pkl.bak")); err == nil {
		t.Fatal("sibling model.pkl.bak must not be downloaded")
	}
}

func TestDownloadDir_empty_prefix_error(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	if err := storage.DownloadDir(ctx, ms, "noexist/", t.TempDir()); err == nil {
		t.Fatal("expected error when prefix has no objects")
	}
}

// ─── ServeHTTP helper ────────────────────────────────────────────────────────

func TestServeHTTP(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	want := "streamed content"
	_ = ms.Put(ctx, "my/key", strings.NewReader(want), int64(len(want)))

	rr := httptest.NewRecorder()
	if err := storage.ServeHTTP(ctx, ms, "my/key", rr); err != nil {
		t.Fatal(err)
	}
	if rr.Body.String() != want {
		t.Errorf("got %q, want %q", rr.Body.String(), want)
	}
}

func TestServeHTTP_missing(t *testing.T) {
	ctx := context.Background()
	ms := storage.NewMemStore()
	err := storage.ServeHTTP(ctx, ms, "no/such", httptest.NewRecorder())
	if err != storage.ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestS3SendsTheSessionToken(t *testing.T) {
	var token string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token = r.Header.Get("X-Amz-Security-Token")
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	st, err := storage.Open("s3://b?s3ForcePathStyle=true&accessKey=a&secretKey=s&sessionToken=temporary&endpoint="+url.QueryEscape(srv.URL), "")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Get(context.Background(), "k")
	if token != "temporary" {
		t.Fatalf("session token sent = %q", token)
	}
}

// Only a store on this host has a folder to use as it is.
func TestHostFolder(t *testing.T) {
	root := t.TempDir()
	local, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"projects/":            filepath.Join(root, "projects"),
		"projects/p/runs/r/s":  filepath.Join(root, "projects", "p", "runs", "r", "s"),
		"projects/../../x":     "",
		"projects/p//double":   "",
		"":                     "",
		"projects/p/uploads/u": filepath.Join(root, "projects", "p", "uploads", "u"),
	} {
		if got, ok := local.HostFolder(key); got != want || ok != (want != "") {
			t.Errorf("%q = %q, %v; want %q", key, got, ok, want)
		}
	}
	s3, err := storage.NewS3Store("b", "", "http://127.0.0.1:1", "a", "s")
	if err != nil {
		t.Fatal(err)
	}
	for _, elsewhere := range []storage.Store{s3, storage.NewHTTPStore("http://127.0.0.1:1", ""), storage.NewMemStore()} {
		if got, ok := elsewhere.HostFolder("projects/"); ok {
			t.Errorf("%T: %q", elsewhere, got)
		}
	}
}
