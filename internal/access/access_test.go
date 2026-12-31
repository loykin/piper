package access_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/store/execstore"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/gin-gonic/gin"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/storage"
	storemod "github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/testutil"
)

func openProjects(t *testing.T, ids ...string) project.ExecutionRepository {
	t.Helper()
	repos, err := execstore.Open(storemod.DBConfig{Path: filepath.Join(t.TempDir(), "execution.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	for _, id := range ids {
		if err := repos.Project.Create(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	return repos.Project
}

func newTokens(projects project.ExecutionRepository) *access.Tokens {
	return &access.Tokens{Key: []byte("test-workload-key"), Projects: projects}
}

// DirectSteps hands a step the server's own store and the work root;
// StoreSteps hands it /store with the project token and the container roots.
func TestStepPlans(t *testing.T) {
	ctx := context.Background()
	projects := openProjects(t, "proj-a")

	direct := access.DirectSteps{StoreURL: "file:///srv/store", StoreToken: "storage-token", WorkRoot: "/srv/out/work"}
	plan, err := direct.Step(ctx, "proj-a")
	if err != nil {
		t.Fatal(err)
	}
	want := access.StepPlan{Access: access.Access{StorageURL: "file:///srv/store", Token: "storage-token"}, InputDir: "/srv/out/work", OutputDir: "/srv/out/work"}
	if plan != want {
		t.Fatalf("direct plan = %+v, want %+v", plan, want)
	}

	tokens := newTokens(projects)
	steps := access.StoreSteps{WorkloadURL: "http://piper:8080/", Tokens: tokens}
	plan, err = steps.Step(ctx, "proj-a")
	if err != nil {
		t.Fatal(err)
	}
	token, err := tokens.Token(ctx, "proj-a")
	if err != nil {
		t.Fatal(err)
	}
	want = access.StepPlan{Access: access.Access{StorageURL: "http://piper:8080/store", Token: token}, InputDir: access.ContainerInputDir, OutputDir: access.ContainerOutputDir}
	if plan != want || !strings.HasPrefix(token, "ppt1.proj-a.") {
		t.Fatalf("store plan = %+v, want %+v", plan, want)
	}
	if _, err := steps.Step(ctx, "missing"); err == nil {
		t.Fatal("Step of an unknown project succeeded")
	}
}

// A token is bound to the project's creation: deleting and re-creating a
// project with the same id rejects the old token.
func TestTokenOfRecreatedProjectIsRejected(t *testing.T) {
	ctx := context.Background()
	projects := openProjects(t, "proj-a")
	p := newTokens(projects)
	old, err := p.Token(ctx, "proj-a")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.Authorize(bearer(old)); err != nil || got != "proj-a" {
		t.Fatalf("Authorize(old) = %q, %v", got, err)
	}
	if err := projects.Delete(ctx, "proj-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Authorize(bearer(old)); err == nil {
		t.Fatal("token of a deleted project accepted")
	}
	if err := projects.Create(ctx, "proj-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Authorize(bearer(old)); err == nil {
		t.Fatal("token of the deleted project accepted for the re-created one")
	}
	fresh, err := p.Token(ctx, "proj-a")
	if err != nil || fresh == old {
		t.Fatalf("Token after re-create = %q, %v; want a new token", fresh, err)
	}
	if got, err := p.Authorize(bearer(fresh)); err != nil || got != "proj-a" {
		t.Fatalf("Authorize(fresh) = %q, %v", got, err)
	}

	// A token under another key, a forged project id and garbage are 401.
	other := &access.Tokens{Key: []byte("other"), Projects: projects}
	otherToken, _ := other.Token(ctx, "proj-a")
	mac := fresh[strings.LastIndex(fresh, ".")+1:]
	for _, bad := range []string{otherToken, "ppt1.proj-b." + mac, "ppt1.proj-a", "ppt1..x", "Basic x", "garbage"} {
		if _, err := p.Authorize(bearer(bad)); err == nil {
			t.Fatalf("Authorize(%q) accepted", bad)
		}
	}
}

// HostFolders gives a host folder: the built-in store's own folder, or a
// remote store's folder copied under the cache root at every start.
// FetchFolders gives a fetch through /store with the project token.
func TestFolderPerRuntime(t *testing.T) {
	ctx := context.Background()
	projects := openProjects(t, "proj-a")
	key := objectkey.Upload("proj-a", "u1")

	root := t.TempDir()
	ls, err := storage.NewLocal(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ls.Put(ctx, key+"weights.bin", strings.NewReader("local"), -1); err != nil {
		t.Fatal(err)
	}
	ms := storage.NewMemStore()
	for _, name := range []string{"weights.bin", "old/gone.txt"} {
		if err := ms.Put(ctx, key+"/"+name, strings.NewReader("remote"), -1); err != nil {
			t.Fatal(err)
		}
	}
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	local := access.HostFolders{Store: ls, CacheRoot: cacheRoot}
	plan, err := local.Folder(ctx, "proj-a", key)
	if err != nil {
		t.Fatal(err)
	}
	if want := objectkey.LocalPath(ls.Root(), key); plan.HostDir != want || plan.Fetch != nil {
		t.Fatalf("local store plan = %+v, want HostDir %s", plan, want)
	}

	remote := access.HostFolders{Store: ms, CacheRoot: cacheRoot}
	plan, err = remote.Folder(ctx, "proj-a", key)
	if err != nil {
		t.Fatal(err)
	}
	if want := objectkey.LocalPath(cacheRoot, key); plan.HostDir != want || plan.Fetch != nil {
		t.Fatalf("remote store plan = %+v, want HostDir %s", plan, want)
	}
	if info, err := os.Stat(plan.HostDir); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("staged folder: %v, %v", info, err)
	}
	// A later start gets what the store has then, in the same folder: a
	// running container has it mounted.
	for name, body := range map[string]string{"weights.bin": "replaced", "sub/new.txt": "new"} {
		if err := ms.Put(ctx, key+"/"+name, strings.NewReader(body), -1); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.Delete(ctx, key+"/old/gone.txt"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(plan.HostDir)
	again, err := remote.Folder(ctx, "proj-a", key)
	if err != nil || again.HostDir != plan.HostDir {
		t.Fatalf("second plan = %+v, %v", again, err)
	}
	if after, err := os.Stat(plan.HostDir); err != nil || !os.SameFile(before, after) {
		t.Fatalf("the model folder was replaced: %v", err)
	}
	if got := readTree(t, plan.HostDir); !maps.Equal(got, map[string]string{"weights.bin": "replaced", "sub/new.txt": "new"}) {
		t.Fatalf("second copy = %v", got)
	}
	// A model that is gone fails the start and leaves the copy alone.
	if err := ms.Delete(ctx, key+"/weights.bin", key+"/sub/new.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Folder(ctx, "proj-a", key); err == nil {
		t.Fatal("Folder of a deleted folder succeeded")
	}
	if got := readTree(t, plan.HostDir); len(got) != 2 {
		t.Fatalf("copy after a failed fetch = %v", got)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(plan.HostDir), ".stage-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}

	tokens := newTokens(projects)
	k := access.FetchFolders{WorkloadURL: "http://piper:8080/", Tokens: tokens}
	plan, err = k.Folder(ctx, "proj-a", key)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := tokens.Token(ctx, "proj-a")
	if plan.HostDir != "" || plan.Fetch == nil || plan.Fetch.Key != key ||
		plan.Fetch.Access != (access.Access{StorageURL: "http://piper:8080/store", Token: token}) {
		t.Fatalf("fetch plan = %+v (fetch %+v)", plan, plan.Fetch)
	}
	if _, err := k.Folder(ctx, "missing", key); err == nil {
		t.Fatal("Folder of an unknown project succeeded")
	}
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func bearer(token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

// /store scopes every request to the token's project, for each backend:
// another project's key or prefix is 403 for GET, PUT and list; no token is
// 401. The client is the HTTPStore workloads use.
func TestStoreRoutesAreProjectScoped(t *testing.T) {
	backends := map[string]func(t *testing.T) storage.Store{
		"local": func(t *testing.T) storage.Store {
			s, err := storage.NewLocal(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			return s
		},
		"mem": func(*testing.T) storage.Store { return storage.NewMemStore() },
		"s3":  fakeS3,
	}
	for name, open := range backends {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store := open(t)
			projects := openProjects(t, "proj-a", "proj-b")
			p := newTokens(projects)
			gin.SetMode(gin.TestMode)
			r := gin.New()
			p.RegisterStore(r, store)
			srv := httptest.NewServer(r)
			t.Cleanup(srv.Close)

			tokenA, err := p.Token(ctx, "proj-a")
			if err != nil {
				t.Fatal(err)
			}
			keyA := objectkey.Artifact("proj-a", "run-1", "train", "model") + "/w.bin"
			keyB := objectkey.Artifact("proj-b", "run-1", "train", "model") + "/w.bin"
			if err := store.Put(ctx, keyB, strings.NewReader("b-bytes"), -1); err != nil {
				t.Fatal(err)
			}

			client := storage.NewHTTPStore(srv.URL+"/store", tokenA)
			if err := client.Put(ctx, keyA, strings.NewReader("a-bytes"), -1); err != nil {
				t.Fatalf("Put own key: %v", err)
			}
			rc, err := client.Get(ctx, keyA)
			if err != nil {
				t.Fatalf("Get own key: %v", err)
			}
			body, _ := io.ReadAll(rc)
			_ = rc.Close()
			if string(body) != "a-bytes" {
				t.Fatalf("Get own key = %q", body)
			}
			objs, err := client.List(ctx, objectkey.Run("proj-a", "run-1"), "")
			if err != nil || len(objs) != 1 || objs[0].Key != keyA {
				t.Fatalf("List own prefix = %+v, %v", objs, err)
			}
			// A name is stored as it is, also with what has a meaning in a URL.
			for _, name := range []string{"r#1.txt", "r#2.txt", "q?x=1.txt", "100%.txt", "50%25.txt", "a b+c.txt"} {
				key := objectkey.Artifact("proj-a", "run-2", "train", "model") + "/" + name
				if err := client.Put(ctx, key, strings.NewReader(name), -1); err != nil {
					t.Fatalf("Put %q: %v", name, err)
				}
				for from, s := range map[string]storage.Store{"store": store, "client": client} {
					rc, err := s.Get(ctx, key)
					if err != nil {
						t.Fatalf("%s: Get %q: %v", from, name, err)
					}
					body, _ := io.ReadAll(rc)
					_ = rc.Close()
					if string(body) != name {
						t.Fatalf("%s: Get %q = %q", from, name, body)
					}
				}
			}

			listURL := func(prefix string) string {
				return srv.URL + "/store/?list=1&prefix=" + prefix
			}
			for _, tc := range []struct {
				method, url, token string
				want               int
			}{
				{http.MethodGet, srv.URL + "/store/" + keyB, tokenA, http.StatusForbidden},
				{http.MethodPut, srv.URL + "/store/" + keyB, tokenA, http.StatusForbidden},
				{http.MethodGet, listURL(objectkey.Project("proj-b")), tokenA, http.StatusForbidden},
				// "projects/proj" would also match "projects/proj-a/…".
				{http.MethodGet, listURL("projects/proj"), tokenA, http.StatusForbidden},
				{http.MethodGet, listURL(""), tokenA, http.StatusForbidden},
				{http.MethodGet, srv.URL + "/store/projects/proj-a/../proj-b/x", tokenA, http.StatusForbidden},
				{http.MethodGet, srv.URL + "/store/" + keyA, "", http.StatusUnauthorized},
				{http.MethodPut, srv.URL + "/store/" + keyA, "", http.StatusUnauthorized},
				{http.MethodGet, listURL(objectkey.Project("proj-a")), "", http.StatusUnauthorized},
				{http.MethodGet, srv.URL + "/store/" + keyA, "ppt1.proj-a.forged", http.StatusUnauthorized},
				{http.MethodDelete, srv.URL + "/store/" + keyA, tokenA, http.StatusNotFound},
			} {
				req, _ := http.NewRequest(tc.method, tc.url, strings.NewReader("x"))
				if tc.token != "" {
					req.Header.Set("Authorization", "Bearer "+tc.token)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != tc.want {
					t.Errorf("%s %s (token %q) = %d, want %d", tc.method, tc.url, tc.token, resp.StatusCode, tc.want)
				}
			}
			// A backslash is a character of the name, not a way out of the project.
			crossing := objectkey.Project("proj-a") + `x\..\..\` + strings.TrimPrefix(strings.ReplaceAll(keyB, "/", `\`), `projects\`)
			if _, err := client.Get(ctx, crossing); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Get %q = %v, want not found", crossing, err)
			}
			if err := client.Put(ctx, crossing, strings.NewReader("a-bytes"), -1); err != nil {
				t.Errorf("Put %q: %v", crossing, err)
			}
			// B's object is untouched.
			rc, err = store.Get(ctx, keyB)
			if err != nil {
				t.Fatal(err)
			}
			body, _ = io.ReadAll(rc)
			_ = rc.Close()
			if string(body) != "b-bytes" {
				t.Fatalf("project B object = %q", body)
			}
			if _, err := store.Get(ctx, keyA); err != nil {
				t.Fatalf("own object missing after DELETE attempt: %v", err)
			}
		})
	}
}

const testBucket = "piper-access-test"

func fakeS3(t *testing.T) storage.Store {
	t.Helper()
	srv := testutil.NewIPv4Server(t, gofakes3.New(s3mem.New()).Server())
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion("us-east-1"),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	if err != nil {
		t.Fatal(err)
	}
	cli := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(srv.URL)
		o.UsePathStyle = true
	})
	if _, err := cli.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String(testBucket)}); err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewS3Store(testBucket, "us-east-1", srv.URL, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// The next attempt of a step starts without what an earlier one stored; other
// steps, a name that only shares the prefix included, keep theirs.
func TestPrepareStepClearsTheStepsOutputs(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemStore()
	old := objectkey.Artifact("p", "r", "train", "model") + "/part-2"
	kept := []string{objectkey.Artifact("p", "r", "prep", "data") + "/x", objectkey.Artifact("p", "r", "train-2", "model") + "/x", objectkey.Artifact("p", "r2", "train", "model") + "/x"}
	for _, key := range append([]string{old}, kept...) {
		if err := store.Put(ctx, key, strings.NewReader("x"), 1); err != nil {
			t.Fatal(err)
		}
	}
	prepare := access.PrepareStep(store, access.DirectSteps{StoreURL: "file:///s"}.Step)
	plan, err := prepare(ctx, &proto.Task{ProjectID: "p", RunID: "r", StepName: "train"})
	if err != nil || plan.Access.StorageURL != "file:///s" {
		t.Fatalf("PrepareStep = %+v, %v", plan, err)
	}
	if _, err := store.Get(ctx, old); err == nil {
		t.Error("the earlier attempt's file is still there")
	}
	for _, key := range kept {
		if _, err := store.Get(ctx, key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
}
