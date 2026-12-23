package srcfetch

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/testutil"
)

// ─── New factory ─────────────────────────────────────────────────────────────

func TestNew_git(t *testing.T) {
	f, err := New(pipeline.Run{Source: "git"}, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.(*GitFetcher); !ok {
		t.Errorf("want *GitFetcher, got %T", f)
	}
}

func TestNew_localWithPathReadsSnapshot(t *testing.T) {
	for _, src := range []string{"", "local"} {
		f, err := New(pipeline.Run{Source: src, Path: "nb.ipynb"}, Config{Store: storage.NewMemStore(), Snapshot: "snapshots/s1/"})
		if err != nil {
			t.Fatalf("source=%q: %v", src, err)
		}
		if sf, ok := f.(*SnapshotFetcher); !ok || sf.Key != "snapshots/s1/" {
			t.Errorf("source=%q: got %#v, want *SnapshotFetcher with the task's key", src, f)
		}
	}
}

func TestNew_localWithoutSnapshotFails(t *testing.T) {
	if _, err := New(pipeline.Run{Path: "nb.ipynb"}, Config{Store: storage.NewMemStore()}); err == nil {
		t.Fatal("expected an error for a local step whose task has no snapshot")
	}
	if _, err := New(pipeline.Run{Source: "ftp", Path: "x"}, Config{}); err == nil {
		t.Fatal("expected an error for an unknown source")
	}
}

// ─── GitFetcher ───────────────────────────────────────────────────────────────

// makeLocalRepo initialises a bare-minimum git repo with one committed file.
func makeLocalRepo(t *testing.T, fileName, content string) string {
	t.Helper()
	dir := t.TempDir()

	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	run("init", "-b", "main")
	run("config", "user.email", "test@test")
	run("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", fileName)
	run("commit", "-m", "init")
	return dir
}

// TestGitFetcher_localRepo clones a file from a local git repository (no network).
func TestGitFetcher_localRepo(t *testing.T) {
	repoDir := makeLocalRepo(t, "train.py", "print('hello')\n")

	f := &GitFetcher{}
	destDir := t.TempDir()
	run := pipeline.Run{
		Source: "git",
		Repo:   "file://" + repoDir,
		Branch: "main",
		Path:   "train.py",
	}

	got, err := f.Fetch(context.Background(), run, destDir)
	if err != nil {
		t.Fatalf("git fetch failed: %v", err)
	}
	if filepath.Base(got) != "train.py" {
		t.Errorf("want train.py, got %q", filepath.Base(got))
	}
	if _, err := os.Stat(got); err != nil {
		t.Errorf("fetched file does not exist: %v", err)
	}
	if _, err := f.Fetch(context.Background(), run, destDir); err == nil {
		t.Error("a checkout into an existing one succeeded; it would run the old commit")
	}
}

func TestGitFetcher_httpBasicAuth(t *testing.T) {
	repoURL := startAuthenticatedGitHTTPRepo(t, "train.py", "print('hello')\n", "git-user", "git-token")
	run := pipeline.Run{
		Source: "git",
		Repo:   repoURL,
		Branch: "main",
		Path:   "train.py",
	}

	_, err := (&GitFetcher{}).Fetch(context.Background(), run, t.TempDir())
	if err == nil {
		t.Fatal("expected auth error without git credentials")
	}

	f := &GitFetcher{cfg: Config{GitUser: "git-user", GitToken: "git-token"}}
	got, err := f.Fetch(context.Background(), run, t.TempDir())
	if err != nil {
		t.Fatalf("git fetch with basic auth failed: %v", err)
	}
	if body, err := os.ReadFile(got); err != nil || !strings.Contains(string(body), "hello") {
		t.Fatalf("fetched body = %q err=%v", string(body), err)
	}
}

func TestGitFetcher_missingRepo(t *testing.T) {
	f := &GitFetcher{}
	run := pipeline.Run{Source: "git", Path: "foo.py"}
	_, err := f.Fetch(context.Background(), run, t.TempDir())
	if err == nil {
		t.Fatal("expected error when repo is empty")
	}
}

func TestGitFetcher_missingPath(t *testing.T) {
	f := &GitFetcher{}
	run := pipeline.Run{Source: "git", Repo: "https://github.com/loykin/piper"}
	_, err := f.Fetch(context.Background(), run, t.TempDir())
	if err == nil {
		t.Fatal("expected error when path is empty")
	}
}

func startAuthenticatedGitHTTPRepo(t *testing.T, fileName, content, user, token string) string {
	t.Helper()
	repoDir := makeLocalRepo(t, fileName, content)
	bareDir := filepath.Join(t.TempDir(), "repo.git")
	runGit(t, "", "clone", "--bare", repoDir, bareDir)

	srv := testutil.NewIPv4Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotToken, ok := r.BasicAuth()
		if !ok || gotUser != user || gotToken != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		serveGitHTTPBackend(t, w, r, filepath.Dir(bareDir))
	}))
	return srv.URL + "/repo.git"
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func serveGitHTTPBackend(t *testing.T, w http.ResponseWriter, r *http.Request, projectRoot string) {
	t.Helper()
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("git", "http-backend")
	cmd.Env = append(os.Environ(),
		"GIT_PROJECT_ROOT="+projectRoot,
		"GIT_HTTP_EXPORT_ALL=1",
		"REQUEST_METHOD="+r.Method,
		"PATH_INFO="+r.URL.Path,
		"QUERY_STRING="+r.URL.RawQuery,
		"CONTENT_TYPE="+r.Header.Get("Content-Type"),
		"CONTENT_LENGTH="+r.Header.Get("Content-Length"),
	)
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git http-backend: %v", err)
	}
	header, payload, ok := bytes.Cut(out, []byte("\r\n\r\n"))
	if !ok {
		header, payload, ok = bytes.Cut(out, []byte("\n\n"))
	}
	if !ok {
		t.Fatalf("git http-backend returned malformed response: %q", string(out))
	}
	status := http.StatusOK
	for _, line := range bytes.Split(header, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		name, value, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		key := string(bytes.TrimSpace(name))
		val := string(bytes.TrimSpace(value))
		if strings.EqualFold(key, "Status") {
			if strings.HasPrefix(val, "403") {
				status = http.StatusForbidden
			} else if strings.HasPrefix(val, "404") {
				status = http.StatusNotFound
			}
			continue
		}
		w.Header().Add(key, val)
	}
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// ─── SnapshotFetcher ─────────────────────────────────────────────────────────

// The whole snapshot is downloaded with its structure, so the entry point
// finds the files submitted next to it.
func TestSnapshotFetcher_downloadsTree(t *testing.T) {
	ctx := context.Background()
	st := storage.NewMemStore()
	for key, body := range map[string]string{
		"snapshots/s1/nb.ipynb":    "{}",
		"snapshots/s1/lib/util.py": "x = 1",
		"snapshots/s2/other.ipynb": "{}",
	} {
		if err := st.Put(ctx, key, strings.NewReader(body), int64(len(body))); err != nil {
			t.Fatal(err)
		}
	}
	dest := t.TempDir()
	got, err := (&SnapshotFetcher{Store: st, Key: "snapshots/s1/"}).Fetch(ctx, pipeline.Run{Path: "nb.ipynb"}, dest)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got != filepath.Join(dest, "nb.ipynb") {
		t.Fatalf("entry = %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "lib", "util.py")); err != nil || string(b) != "x = 1" {
		t.Fatalf("lib/util.py = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "other.ipynb")); !os.IsNotExist(err) {
		t.Fatalf("another snapshot's file was downloaded: %v", err)
	}
}
