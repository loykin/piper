package serving

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// stubServingRepo is an in-memory Repository for handler tests.
type stubServingRepo struct {
	services map[string]*Service
}

func newStubServingRepo(svcs ...*Service) *stubServingRepo {
	m := make(map[string]*Service, len(svcs))
	for _, s := range svcs {
		m[s.Name] = s
	}
	return &stubServingRepo{services: m}
}

func (r *stubServingRepo) Create(_ context.Context, svc *Service) error {
	r.services[svc.Name] = svc
	return nil
}
func (r *stubServingRepo) Get(_ context.Context, _, name string) (*Service, error) {
	return r.services[name], nil
}
func (r *stubServingRepo) Update(_ context.Context, svc *Service) error {
	r.services[svc.Name] = svc
	return nil
}
func (r *stubServingRepo) Upsert(_ context.Context, svc *Service) error {
	r.services[svc.Name] = svc
	return nil
}
func (r *stubServingRepo) SetStatus(_ context.Context, _, name, status, _ string) error {
	if s, ok := r.services[name]; ok {
		s.Status = status
	}
	return nil
}
func (r *stubServingRepo) SetStatusEndpoint(_ context.Context, _, name, status, _, endpoint string) error {
	if s, ok := r.services[name]; ok {
		s.Status = status
		if endpoint != "" {
			s.Endpoint = endpoint
		}
	}
	return nil
}
func (r *stubServingRepo) SetRuntime(_ context.Context, svc *Service) error {
	if s, ok := r.services[svc.Name]; ok {
		if s.Status != StatusStopped && s.Status != StatusFailed {
			s.Endpoint, s.PID = svc.Endpoint, svc.PID
		}
		s.Namespace, s.RuntimeID = svc.Namespace, svc.RuntimeID
	}
	return nil
}
func (r *stubServingRepo) List(_ context.Context, _ string, _, _ int) ([]*Service, error) {
	out := make([]*Service, 0, len(r.services))
	for _, s := range r.services {
		out = append(out, s)
	}
	return out, nil
}
func (r *stubServingRepo) Count(_ context.Context, _ string) (int, error) {
	return len(r.services), nil
}
func (r *stubServingRepo) Delete(_ context.Context, _, name string) error {
	delete(r.services, name)
	return nil
}
func (r *stubServingRepo) AppendHistory(_ context.Context, _ *Service) error {
	return nil
}
func (r *stubServingRepo) ListHistory(_ context.Context, _ string, _ history.Filter) ([]*ServiceHistory, error) {
	return nil, nil
}
func (r *stubServingRepo) CountHistory(_ context.Context, _ string, _ history.Filter) (int, error) {
	return 0, nil
}
func (r *stubServingRepo) PurgeHistoryBefore(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

func injectProjectCtx(id string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := project.WithContext(c.Request.Context(), project.Context{ID: id, Role: security.ProjectRoleAdmin})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func newServingRouter(deps HandlerDeps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(deps).RegisterRoutes(project.NewRoleRoutes(r.Group("", injectProjectCtx("test-proj"))))
	return r
}

func TestListServices(t *testing.T) {
	repo := newStubServingRepo(&Service{Name: "fraud-detector", Status: StatusRunning})
	router := newServingRouter(HandlerDeps{Services: repo})

	req := httptest.NewRequest(http.MethodGet, "/services", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var svcs []ServiceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &svcs); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(svcs) != 1 || svcs[0].Name != "fraud-detector" {
		t.Fatalf("unexpected services: %+v", svcs)
	}
}

const createServiceBody = `{"yaml":"apiVersion: piper/v1\nkind: ModelService\nmetadata:\n  name: my-model\nspec:\n  model:\n    from_upload: model\n  run:\n    command: [serve]\n    port: 8080\n  driver: {}\n"}`

func TestCreateService(t *testing.T) {
	repo := newStubServingRepo()
	deployed := false
	router := newServingRouter(HandlerDeps{
		Services: repo,
		Deploy: func(_ context.Context, _ string, yamlBytes []byte) (*Service, error) {
			deployed = true
			svc := &Service{Name: "my-model", Status: StatusRunning}
			_ = repo.Upsert(context.Background(), svc)
			return svc, nil
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/services", strings.NewReader(createServiceBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if !deployed {
		t.Fatal("Deploy was not called")
	}
}

// A name in use is replaced only when the request says so.
func TestCreateServiceOverExistingNeedsReplace(t *testing.T) {
	deploys := 0
	router := newServingRouter(HandlerDeps{
		Services: newStubServingRepo(&Service{Name: "my-model", Status: StatusRunning, Endpoint: "http://h:1"}),
		Deploy: func(context.Context, string, []byte) (*Service, error) {
			deploys++
			return &Service{Name: "my-model"}, nil
		},
	})
	post := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/services"+query, strings.NewReader(createServiceBody))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := post("")
	var answer httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	want := `service "my-model" already exists (running, http://h:1); replacing it stops it and records it in the service history`
	if rec.Code != http.StatusConflict || answer.Code != "service_exists" || answer.Error != want || deploys != 0 {
		t.Fatalf("deploy over a service = %d %+v, %d deploys", rec.Code, answer, deploys)
	}
	if rec := post("?replace=true"); rec.Code != http.StatusCreated || deploys != 1 {
		t.Fatalf("replace = %d %s, %d deploys", rec.Code, rec.Body.String(), deploys)
	}
}

func TestGetServiceNotFound(t *testing.T) {
	router := newServingRouter(HandlerDeps{Services: newStubServingRepo()})

	req := httptest.NewRequest(http.MethodGet, "/services/nonexistent", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestGetServiceFound(t *testing.T) {
	repo := newStubServingRepo(&Service{Name: "model-v1", Status: StatusRunning, Endpoint: "http://localhost:8000"})
	router := newServingRouter(HandlerDeps{Services: repo})

	req := httptest.NewRequest(http.MethodGet, "/services/model-v1", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var svc ServiceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &svc); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if svc.Name != "model-v1" {
		t.Fatalf("Name = %q, want model-v1", svc.Name)
	}
}

func TestDeleteService(t *testing.T) {
	repo := newStubServingRepo(&Service{Name: "old-model", Status: StatusStopped})
	deletedName := ""
	router := newServingRouter(HandlerDeps{
		Services: repo,
		Delete: func(_ context.Context, _, name string) error {
			deletedName = name
			delete(repo.services, name)
			return nil
		},
	})

	req := httptest.NewRequest(http.MethodDelete, "/services/old-model", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if deletedName != "old-model" {
		t.Fatalf("Delete called with %q, want old-model", deletedName)
	}
	if _, ok := repo.services["old-model"]; ok {
		t.Fatal("service was not deleted from repo")
	}
}

func TestDeleteServiceNotFound(t *testing.T) {
	router := newServingRouter(HandlerDeps{
		Services: newStubServingRepo(),
		Delete: func(_ context.Context, _, name string) error {
			return fmt.Errorf("%w: service %q", ErrNotFound, name)
		},
	})

	req := httptest.NewRequest(http.MethodDelete, "/services/nonexistent", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestRestartService(t *testing.T) {
	repo := newStubServingRepo(&Service{Name: "live-model", Status: StatusRunning})
	restarted := ""
	router := newServingRouter(HandlerDeps{
		Services: repo,
		Restart: func(_ context.Context, _, name string) error {
			restarted = name
			return nil
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/services/live-model/restart", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if restarted != "live-model" {
		t.Fatalf("Restart called with %q, want live-model", restarted)
	}
}
