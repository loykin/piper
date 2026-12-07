// Package access owns how a workload reaches the artifact store
// (docs/design/project-isolation.md §6, the planAccess owner): the store URL
// and project token a step gets, the step's local input and output roots, and
// the /store routes docker and k8s workloads call back into.
//
//	           | baremetal                    | docker / k8s
//	Access     | the server's own store URL   | WorkloadURL + "/store", project token
//	           | and storage.token            |
//	InputDir   | WorkRoot                     | /piper-inputs
//	OutputDir  | WorkRoot                     | /piper-outputs
//
// A service's model folder (Model) is a host folder for baremetal and docker
// (under the built-in store's root, or a copy staged under CacheRoot) and,
// for k8s, a fetch through WorkloadURL + "/store" with the project token.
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

// Runtime types, as in runtime.type.
const (
	RuntimeBaremetal = "baremetal"
	RuntimeDocker    = "docker"
	RuntimeK8s       = "k8s"
)

// Container-side step roots for docker and k8s. Drivers create and mount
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

// Config configures a Planner.
type Config struct {
	Runtime     string // runtime.type
	WorkloadURL string // runtime.workload_url (docker, k8s)
	Key         []byte // server.workload_key (docker, k8s)
	Store       storage.Store
	StoreURL    string // server-side storage URL incl. injected credential (baremetal)
	StoreToken  string // storage.token (baremetal)
	WorkRoot    string // OutputDir/work (baremetal)
	CacheRoot   string // OutputDir/cache (baremetal, docker): staged model folders
	Projects    project.ExecutionRepository
}

// Planner is the planAccess owner.
type Planner struct {
	cfg Config
}

// New validates cfg for its runtime.
func New(cfg Config) (*Planner, error) {
	switch cfg.Runtime {
	case RuntimeBaremetal:
		if cfg.StoreURL == "" {
			return nil, errors.New("access: the store URL is required for the baremetal runtime")
		}
		if cfg.WorkRoot == "" {
			return nil, errors.New("access: the work root is required for the baremetal runtime")
		}
		if cfg.Store == nil || cfg.CacheRoot == "" {
			return nil, errors.New("access: the store and the cache root are required for the baremetal runtime")
		}
	case RuntimeDocker, RuntimeK8s:
		cfg.WorkloadURL = strings.TrimRight(strings.TrimSpace(cfg.WorkloadURL), "/")
		if cfg.WorkloadURL == "" {
			return nil, fmt.Errorf("access: runtime.workload_url is required for the %s runtime", cfg.Runtime)
		}
		if len(cfg.Key) == 0 {
			return nil, fmt.Errorf("access: server.workload_key is required for the %s runtime", cfg.Runtime)
		}
		if cfg.Store == nil {
			return nil, errors.New("access: the store is required")
		}
		if cfg.Projects == nil {
			return nil, errors.New("access: the project repository is required")
		}
		if cfg.Runtime == RuntimeDocker && cfg.CacheRoot == "" {
			return nil, errors.New("access: the cache root is required for the docker runtime")
		}
	default:
		return nil, fmt.Errorf("access: unknown runtime %q", cfg.Runtime)
	}
	return &Planner{cfg: cfg}, nil
}

// Step plans one pipeline step of projectID.
func (p *Planner) Step(ctx context.Context, projectID string) (StepPlan, error) {
	if p.cfg.Runtime == RuntimeBaremetal {
		return StepPlan{
			Access:    Access{StorageURL: p.cfg.StoreURL, Token: p.cfg.StoreToken},
			InputDir:  p.cfg.WorkRoot,
			OutputDir: p.cfg.WorkRoot,
		}, nil
	}
	token, err := p.Token(ctx, projectID)
	if err != nil {
		return StepPlan{}, err
	}
	return StepPlan{
		Access:    Access{StorageURL: p.cfg.WorkloadURL + storePath, Token: token},
		InputDir:  ContainerInputDir,
		OutputDir: ContainerOutputDir,
	}, nil
}

// Model plans how a service of projectID gets the model folder m. Baremetal
// and docker get a host folder: the folder itself under the built-in store's
// root, or a copy of a remote store's folder staged once under CacheRoot and
// reused (a key never changes content: run artifacts are written once per
// run, uploads once per id). K8s gets a fetch of m.Key through /store with
// the project token; the raw store credentials never reach the workload.
func (p *Planner) Model(ctx context.Context, projectID string, m artifact.Model) (serving.ModelPlan, error) {
	if p.cfg.Runtime == RuntimeK8s {
		token, err := p.Token(ctx, projectID)
		if err != nil {
			return serving.ModelPlan{}, err
		}
		return serving.ModelPlan{Fetch: &serving.ModelFetch{
			Access: Access{StorageURL: p.cfg.WorkloadURL + storePath, Token: token},
			Key:    m.Key,
		}}, nil
	}
	if ls, ok := p.cfg.Store.(*storage.LocalStore); ok {
		return serving.ModelPlan{HostDir: objectkey.LocalPath(ls.Root(), m.Key)}, nil
	}
	dest := objectkey.LocalPath(p.cfg.CacheRoot, m.Key)
	if _, err := os.Stat(dest); err == nil {
		return serving.ModelPlan{HostDir: dest}, nil
	}
	// Stage into a sibling and rename, so a failed or concurrent download
	// never leaves a partial folder at dest.
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return serving.ModelPlan{}, fmt.Errorf("stage local copy of %s: %w", m.Key, err)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".stage-")
	if err != nil {
		return serving.ModelPlan{}, fmt.Errorf("stage local copy of %s: %w", m.Key, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	// MkdirTemp creates 0700; the container's user must be able to read it.
	if err := os.Chmod(tmp, 0o755); err != nil {
		return serving.ModelPlan{}, fmt.Errorf("stage local copy of %s: %w", m.Key, err)
	}
	if err := storage.DownloadDir(ctx, p.cfg.Store, m.Key, tmp); err != nil {
		return serving.ModelPlan{}, fmt.Errorf("stage local copy of %s: %w", m.Key, err)
	}
	if err := os.Rename(tmp, dest); err != nil {
		if _, statErr := os.Stat(dest); statErr != nil {
			return serving.ModelPlan{}, fmt.Errorf("stage local copy of %s: %w", m.Key, err)
		}
	}
	return serving.ModelPlan{HostDir: dest}, nil
}

// Token returns projectID's project token, read from its row now.
func (p *Planner) Token(ctx context.Context, projectID string) (string, error) {
	if len(p.cfg.Key) == 0 {
		return "", errors.New("access: project tokens need server.workload_key")
	}
	createdAt, err := p.createdAt(ctx, projectID)
	if err != nil {
		return "", err
	}
	return tokenPrefix + projectID + "." + base64.RawURLEncoding.EncodeToString(p.mac(projectID, createdAt)), nil
}

// Authorize returns the project whose token the request carries as
// "Authorization: Bearer <token>". Every token failure wraps ErrUnauthorized;
// any other error is a repository failure.
func (p *Planner) Authorize(r *http.Request) (string, error) {
	auth := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || token == "" {
		return "", fmt.Errorf("%w: no token", ErrUnauthorized)
	}
	rest, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok || len(p.cfg.Key) == 0 {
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

func (p *Planner) createdAt(ctx context.Context, projectID string) (string, error) {
	row, err := p.cfg.Projects.Get(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("access: read project %s: %w", projectID, err)
	}
	if row == nil {
		return "", fmt.Errorf("%w %s", ErrUnknownProject, projectID)
	}
	return row.CreatedAt.UTC().Format(time.RFC3339Nano), nil
}

func (p *Planner) mac(projectID, createdAt string) []byte {
	m := hmac.New(sha256.New, p.cfg.Key)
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
func (p *Planner) RegisterStore(r gin.IRoutes) {
	r.PUT(storePath+"/*key", func(c *gin.Context) {
		key := strings.TrimPrefix(c.Param("key"), "/")
		if !p.authorizeKey(c, key) {
			return
		}
		if err := p.cfg.Store.Put(c.Request.Context(), key, c.Request.Body, c.Request.ContentLength); err != nil {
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
			objs, err := p.cfg.Store.List(c.Request.Context(), prefix, c.Query("delimiter"))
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
		rc, err := p.cfg.Store.Get(c.Request.Context(), key)
		if errors.Is(err, storage.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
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
func (p *Planner) authorizeKey(c *gin.Context, key string) bool {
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
