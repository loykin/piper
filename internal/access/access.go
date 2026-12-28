// Package access owns how a workload reaches the artifact store
// (docs/design/project-isolation.md §6, the planAccess owner): the store URL
// and project token a step gets, the step's local input and output roots, a
// service's model folder, and the /store routes workloads call back into.
//
// Each concern has one implementation per strategy; the composition root
// (internal/execplane/runtime_composition.go) picks one of each for the
// installation's runtime:
//
//	Steps   DirectSteps: the server's own store URL and storage.token,
//	                     inputs and outputs under WorkRoot
//	        StoreSteps:  WorkloadURL + "/store" with the project token,
//	                     inputs and outputs at /piper-inputs, /piper-outputs
//	Models  HostModels:  a host folder (under the built-in store's root, or
//	                     a copy under CacheRoot)
//	        FetchModels: a fetch through WorkloadURL + "/store" with the
//	                     project token
//
// A project token is
//
//	"ppt1." + p + "." + base64url(HMAC-SHA256(workload_key,
//	    "piper/project-token/v1\x00" + p + "\x00" + created_at))
//
// where created_at is this installation's projects.created_at in RFC 3339
// UTC with nanoseconds. It is bound to the project's creation, so a deleted
// and re-created project with the same id rejects old tokens. Rotating the
// key invalidates every token.
package access

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
)

// Container-side step roots of StoreSteps. Drivers create and mount
// whatever ExecSpec.InputDir/OutputDir name; these values exist only here.
const (
	ContainerInputDir  = "/piper-inputs"
	ContainerOutputDir = "/piper-outputs"
)

// storePath is the route prefix of the workload store endpoint.
const storePath = "/store"

const (
	tokenPrefix  = "ppt1."
	tokenContext = "piper/project-token/v1\x00"
)

// ErrUnauthorized marks a request or token /store must answer with 401: no
// token, a malformed one, an unknown project, or a MAC mismatch.
var ErrUnauthorized = errors.New("access: invalid project token")

// ErrUnknownProject is returned by Token for a project this installation has
// no row for.
var ErrUnknownProject = errors.New("access: unknown project")

// Access is a workload's way into the artifact store; it is written into the
// task file (and, for serving, the access Secret).
type Access = proto.Access

// StepPlan is what one pipeline step gets: store access and the local roots
// the agent stages inputs in and writes outputs to.
type StepPlan struct {
	Access    Access
	InputDir  string
	OutputDir string
}

// PrepareStep returns what a runtime calls right before it starts an attempt of
// a step: it deletes what an earlier attempt stored, so the outputs of two
// attempts never mix, and answers the step's plan. The server deletes, not the
// step: /store has no DELETE.
func PrepareStep(store storage.Store, plan func(ctx context.Context, projectID string) (StepPlan, error)) func(context.Context, *proto.Task) (StepPlan, error) {
	return func(ctx context.Context, task *proto.Task) (StepPlan, error) {
		if err := storage.DeletePrefix(ctx, store, objectkey.Step(task.ProjectID, task.RunID, task.StepName)); err != nil {
			return StepPlan{}, fmt.Errorf("clear outputs of an earlier attempt: %w", err)
		}
		return plan(ctx, task.ProjectID)
	}
}

// Tokens issues and checks project tokens and serves /store with them.
type Tokens struct {
	Key      []byte // server.workload_key
	Projects project.ExecutionRepository
}

// workloadStoreURL is the store URL a workload dials: runtime.workload_url
// + "/store".
func workloadStoreURL(workloadURL string) string {
	return strings.TrimRight(strings.TrimSpace(workloadURL), "/") + storePath
}

// DirectSteps plans steps that run on the server's host and use the
// server's own store directly (baremetal).
type DirectSteps struct {
	StoreURL   string // server-side storage URL incl. injected credential
	StoreToken string // storage.token
	WorkRoot   string // OutputDir/work
}

// Step plans one pipeline step of projectID.
func (d DirectSteps) Step(context.Context, string) (StepPlan, error) {
	return StepPlan{
		Access:    Access{StorageURL: d.StoreURL, Token: d.StoreToken},
		InputDir:  d.WorkRoot,
		OutputDir: d.WorkRoot,
	}, nil
}

// StoreSteps plans steps that run isolated (a container or a pod) and reach
// the store only through /store with their project's token (docker, k8s).
type StoreSteps struct {
	WorkloadURL string // runtime.workload_url
	Tokens      *Tokens
}

// Step plans one pipeline step of projectID.
func (s StoreSteps) Step(ctx context.Context, projectID string) (StepPlan, error) {
	token, err := s.Tokens.Token(ctx, projectID)
	if err != nil {
		return StepPlan{}, err
	}
	return StepPlan{
		Access:    Access{StorageURL: workloadStoreURL(s.WorkloadURL), Token: token},
		InputDir:  ContainerInputDir,
		OutputDir: ContainerOutputDir,
	}, nil
}

// FetchModels gives a service a fetch of its model folder through /store
// with the project token; the raw store credentials never reach the
// workload (k8s).
type FetchModels struct {
	WorkloadURL string // runtime.workload_url
	Tokens      *Tokens
}

// Model plans how a service of projectID gets the model folder m.
func (f FetchModels) Model(ctx context.Context, projectID string, m artifact.Model) (serving.ModelPlan, error) {
	token, err := f.Tokens.Token(ctx, projectID)
	if err != nil {
		return serving.ModelPlan{}, err
	}
	return serving.ModelPlan{Fetch: &serving.ModelFetch{
		Access: Access{StorageURL: workloadStoreURL(f.WorkloadURL), Token: token},
		Key:    m.Key,
	}}, nil
}

// HostModels gives a service a host folder (baremetal, docker): the folder
// itself under the built-in store's root, or a copy of a remote store's
// folder under CacheRoot, fetched at every start as FetchModels does.
type HostModels struct {
	Store     storage.Store
	CacheRoot string // OutputDir/cache
}

// Model plans how a service of projectID gets the model folder m.
func (h HostModels) Model(ctx context.Context, _ string, m artifact.Model) (serving.ModelPlan, error) {
	if ls, ok := h.Store.(*storage.LocalStore); ok {
		return serving.ModelPlan{HostDir: objectkey.LocalPath(ls.Root(), m.Key)}, nil
	}
	dest := objectkey.LocalPath(h.CacheRoot, m.Key)
	if err := h.copyModel(ctx, m.Key, dest); err != nil {
		return serving.ModelPlan{}, fmt.Errorf("copy model %s to this host: %w", m.Key, err)
	}
	return serving.ModelPlan{HostDir: dest}, nil
}

// copyModel makes dest hold what the store has under key now. The files
// arrive in a sibling folder first, so a failed download leaves dest alone.
// dest itself stays: a running container has that very folder mounted.
func (h HostModels) copyModel(ctx context.Context, key, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".stage-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := storage.DownloadDir(ctx, h.Store, key, tmp); err != nil {
		return err
	}
	// What the store no longer has goes first.
	err = filepath.WalkDir(dest, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dest {
			return err
		}
		fetched, err := os.Stat(filepath.Join(tmp, strings.TrimPrefix(path, dest)))
		if err == nil && fetched.IsDir() == d.IsDir() {
			return nil
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	return filepath.WalkDir(tmp, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		to := filepath.Join(dest, strings.TrimPrefix(path, tmp))
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		return os.Rename(path, to)
	})
}

// Token returns projectID's project token, read from its row now.
func (p *Tokens) Token(ctx context.Context, projectID string) (string, error) {
	createdAt, err := p.createdAt(ctx, projectID)
	if err != nil {
		return "", err
	}
	return tokenPrefix + projectID + "." + base64.RawURLEncoding.EncodeToString(p.mac(projectID, createdAt)), nil
}

// Authorize returns the project whose token the request carries as
// "Authorization: Bearer <token>". Every token failure wraps ErrUnauthorized;
// any other error is a repository failure.
func (p *Tokens) Authorize(r *http.Request) (string, error) {
	auth := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || token == "" {
		return "", fmt.Errorf("%w: no token", ErrUnauthorized)
	}
	rest, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok || len(p.Key) == 0 {
		return "", ErrUnauthorized
	}
	projectID, sig, ok := strings.Cut(rest, ".")
	if !ok || projectID == "" || sig == "" {
		return "", ErrUnauthorized
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return "", ErrUnauthorized
	}
	createdAt, err := p.createdAt(r.Context(), projectID)
	if errors.Is(err, ErrUnknownProject) {
		return "", ErrUnauthorized
	}
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare(got, p.mac(projectID, createdAt)) != 1 {
		return "", ErrUnauthorized
	}
	return projectID, nil
}

func (p *Tokens) createdAt(ctx context.Context, projectID string) (string, error) {
	row, err := p.Projects.Get(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("access: read project %s: %w", projectID, err)
	}
	if row == nil {
		return "", fmt.Errorf("%w %s", ErrUnknownProject, projectID)
	}
	return row.CreatedAt.UTC().Format(time.RFC3339Nano), nil
}

func (p *Tokens) mac(projectID, createdAt string) []byte {
	m := hmac.New(sha256.New, p.Key)
	m.Write([]byte(tokenContext + projectID + "\x00" + createdAt))
	return m.Sum(nil)
}

// IsStoreRoute reports whether a gin FullPath is a /store route, which
// carries artifact bodies and so gets the blob body limit.
func IsStoreRoute(fullPath string) bool {
	return strings.HasPrefix(fullPath, storePath+"/")
}

// RegisterStore mounts the workload store routes on r:
//
//	PUT /store/*key                      upload (streamed)
//	GET /store/*key                      download (streamed)
//	GET /store/?list=1&prefix=…[&delimiter=…]  list (JSON []storage.ObjectInfo)
//
// Every request needs a project token (401) and may touch only keys under
// that project's "projects/<p>/" prefix (403). There is no DELETE: no
// workload deletes objects.
func (p *Tokens) RegisterStore(r gin.IRoutes, store storage.Store) {
	r.PUT(storePath+"/*key", func(c *gin.Context) {
		key := strings.TrimPrefix(c.Param("key"), "/")
		if !p.authorizeKey(c, key) {
			return
		}
		if err := store.Put(c.Request.Context(), key, c.Request.Body, c.Request.ContentLength); err != nil {
			httpx.InternalError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	r.GET(storePath+"/*key", func(c *gin.Context) {
		if c.Query("list") == "1" {
			prefix := c.Query("prefix")
			if !p.authorizeKey(c, prefix) {
				return
			}
			objs, err := store.List(c.Request.Context(), prefix, c.Query("delimiter"))
			if err != nil {
				httpx.InternalError(c, err)
				return
			}
			c.JSON(http.StatusOK, objs)
			return
		}
		key := strings.TrimPrefix(c.Param("key"), "/")
		if !p.authorizeKey(c, key) {
			return
		}
		rc, err := store.Get(c.Request.Context(), key)
		if errors.Is(err, storage.ErrNotFound) {
			httpx.Error(c, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		defer func() { _ = rc.Close() }()
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, rc)
	})
}

// authorizeKey answers 401 or 403 and returns false unless the request's
// token names the project that owns key (a key or a list prefix).
func (p *Tokens) authorizeKey(c *gin.Context, key string) bool {
	projectID, err := p.Authorize(c.Request)
	if errors.Is(err, ErrUnauthorized) {
		security.RespondUnauthorized(c, "a project token is required")
		return false
	}
	if err != nil {
		httpx.InternalError(c, err)
		return false
	}
	owner, ok := objectkey.ProjectOf(key)
	if !ok || owner != projectID || !strings.HasPrefix(key, objectkey.Project(projectID)) {
		security.RespondForbidden(c, "key is outside the token's project")
		return false
	}
	return true
}
