package access_test

import (
	"context"
	"io"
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
	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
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

func newPlanner(t *testing.T, runtime string, store storage.Store, projects project.ExecutionRepository) *access.Planner {
	t.Helper()
	p, err := access.New(access.Config{
		Runtime:     runtime,
		WorkloadURL: "http://piper:8080/",
		Key:         []byte("test-workload-key"),
		Store:       store,
		StoreURL:    "file:///srv/store",
		StoreToken:  "storage-token",
		WorkRoot:    "/srv/out/work",
		CacheRoot:   "/srv/out/cache",
		Projects:    projects,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStepPlanPerRuntime(t *testing.T) {
	ctx := context.Background()
	projects := openProjects(t, "proj-a")

	bm := newPlanner(t, access.RuntimeBaremetal, storage.NewMemStore(), projects)
	plan, err := bm.Step(ctx, "proj-a")
	if err != nil {
		t.Fatal(err)
	}
	want := access.StepPlan{Access: access.Access{StorageURL: "file:///srv/store", Token: "storage-token"}, InputDir: "/srv/out/work", OutputDir: "/srv/out/work"}
	if plan != want {
		t.Fatalf("baremetal plan = %+v, want %+v", plan, want)
	}

	for _, runtime := range []string{access.RuntimeDocker, access.RuntimeK8s} {
		p := newPlanner(t, runtime, storage.NewMemStore(), projects)
		plan, err := p.Step(ctx, "proj-a")
		if err != nil {
			t.Fatal(err)
		}
		token, err := p.Token(ctx, "proj-a")
		if err != nil {
			t.Fatal(err)
		}
		want := access.StepPlan{Access: access.Access{StorageURL: "http://piper:8080/store", Token: token}, InputDir: access.ContainerInputDir, OutputDir: access.ContainerOutputDir}
		if plan != want || !strings.HasPrefix(token, "ppt1.proj-a.") {
			t.Fatalf("%s plan = %+v, want %+v", runtime, plan, want)
		}
		if _, err := p.Step(ctx, "missing"); err == nil {
			t.Fatalf("%s: Step of an unknown project succeeded", runtime)
		}
	}
}

func TestNewRequiresWorkloadSettings(t *testing.T) {
	projects := openProjects(t)
	for _, cfg := range []access.Config{
		{Runtime: access.RuntimeDocker, Key: []byte("k"), Store: storage.NewMemStore(), Projects: projects},
		{Runtime: access.RuntimeK8s, WorkloadURL: "http://piper", Store: storage.NewMemStore(), Projects: projects},
		{Runtime: access.RuntimeBaremetal, WorkRoot: "/w"},
		{Runtime: access.RuntimeBaremetal, StoreURL: "file:///s", WorkRoot: "/w", CacheRoot: "/c"},
		{Runtime: access.RuntimeDocker, WorkloadURL: "http://piper", Key: []byte("k"), Store: storage.NewMemStore(), Projects: projects},
		{Runtime: "", StoreURL: "file:///s", WorkRoot: "/w"},
	} {
		if _, err := access.New(cfg); err == nil {
			t.Fatalf("New(%+v) succeeded", cfg)
		}
	}
}

// A token is bound to the project's creation: deleting and re-creating a
// project with the same id rejects the old token.
func TestTokenOfRecreatedProjectIsRejected(t *testing.T) {
	ctx := context.Background()
	projects := openProjects(t, "proj-a")
	p := newPlanner(t, access.RuntimeDocker, storage.NewMemStore(), projects)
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
	other, err := access.New(access.Config{Runtime: access.RuntimeDocker, WorkloadURL: "http://piper", Key: []byte("other"), Store: storage.NewMemStore(), CacheRoot: "/c", Projects: projects})
	if err != nil {
		t.Fatal(err)
	}
	otherToken, _ := other.Token(ctx, "proj-a")
	mac := fresh[strings.LastIndex(fresh, ".")+1:]
	for _, bad := range []string{otherToken, "ppt1.proj-b." + mac, "ppt1.proj-a", "ppt1..x", "Basic x", "garbage"} {
		if _, err := p.Authorize(bearer(bad)); err == nil {
			t.Fatalf("Authorize(%q) accepted", bad)
		}
	}
}

// Model gives baremetal and docker a host folder: the built-in store's own
// folder, or a remote store's folder staged once under the cache root and
// reused. K8s gets a fetch through /store with the project token.
func TestModelPlanPerRuntime(t *testing.T) {
	ctx := context.Background()
	projects := openProjects(t, "proj-a")
	key := objectkey.Upload("proj-a", "u1")
	m := artifact.Model{Key: key}

	root := t.TempDir()
	ls, err := storage.NewLocal(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ls.Put(ctx, key+"/weights.bin", strings.NewReader("local"), -1); err != nil {
		t.Fatal(err)
	}
	ms := storage.NewMemStore()
	if err := ms.Put(ctx, key+"/weights.bin", strings.NewReader("remote"), -1); err != nil {
		t.Fatal(err)
	}
	for _, runtime := range []string{access.RuntimeBaremetal, access.RuntimeDocker} {
		cacheRoot := filepath.Join(t.TempDir(), "cache")
		p := plannerWithCache(t, runtime, ls, projects, cacheRoot)
		plan, err := p.Model(ctx, "proj-a", m)
		if err != nil {
			t.Fatal(err)
		}
		if want := objectkey.LocalPath(ls.Root(), key); plan.HostDir != want || plan.Fetch != nil {
			t.Fatalf("%s local store plan = %+v, want HostDir %s", runtime, plan, want)
		}

		p = plannerWithCache(t, runtime, ms, projects, cacheRoot)
		plan, err = p.Model(ctx, "proj-a", m)
		if err != nil {
			t.Fatal(err)
		}
		if want := objectkey.LocalPath(cacheRoot, key); plan.HostDir != want || plan.Fetch != nil {
			t.Fatalf("%s remote store plan = %+v, want HostDir %s", runtime, plan, want)
		}
		if info, err := os.Stat(plan.HostDir); err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("%s staged folder: %v, %v", runtime, info, err)
		}
		// Staged once: the cached copy is reused after the source goes away.
		if err := ms.Delete(ctx, key+"/weights.bin"); err != nil {
			t.Fatal(err)
		}
		again, err := p.Model(ctx, "proj-a", m)
		if err != nil || again.HostDir != plan.HostDir {
			t.Fatalf("%s second plan = %+v, %v", runtime, again, err)
		}
		if data, err := os.ReadFile(filepath.Join(again.HostDir, "weights.bin")); err != nil || string(data) != "remote" {
			t.Fatalf("%s cached copy: %q, %v", runtime, data, err)
		}
		if err := ms.Put(ctx, key+"/weights.bin", strings.NewReader("remote"), -1); err != nil {
			t.Fatal(err)
		}
	}

	k := newPlanner(t, access.RuntimeK8s, ms, projects)
	plan, err := k.Model(ctx, "proj-a", m)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := k.Token(ctx, "proj-a")
	if plan.HostDir != "" || plan.Fetch == nil || plan.Fetch.Key != key ||
		plan.Fetch.Access != (access.Access{StorageURL: "http://piper:8080/store", Token: token}) {
		t.Fatalf("k8s plan = %+v (fetch %+v)", plan, plan.Fetch)
	}
	if _, err := k.Model(ctx, "missing", m); err == nil {
		t.Fatal("k8s Model of an unknown project succeeded")
	}
}

func plannerWithCache(t *testing.T, runtime string, store storage.Store, projects project.ExecutionRepository, cacheRoot string) *access.Planner {
	t.Helper()
	p, err := access.New(access.Config{
		Runtime:     runtime,
		WorkloadURL: "http://piper:8080",
		Key:         []byte("test-workload-key"),
		Store:       store,
		StoreURL:    "file:///srv/store",
		WorkRoot:    "/srv/out/work",
		CacheRoot:   cacheRoot,
		Projects:    projects,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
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
			p := newPlanner(t, access.RuntimeK8s, store, projects)
			gin.SetMode(gin.TestMode)
			r := gin.New()
			p.RegisterStore(r)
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
