package execplane

import (
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"bytes"
	"context"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store/listsql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/controlplane"

	"github.com/gin-gonic/gin"
)

// TestListEndpointsNeverReturnNull walks every parameter-free (other than
// :project_id) GET route on an empty installation and asserts none answers
// 200 with a JSON `null` body. Go's nil slices encode as null, and the
// frontend treats a non-array list response as a contract violation rather
// than silently rendering it as an empty list.
func TestListEndpointsNeverReturnNull(t *testing.T) {
	const projectID = "contract-project"
	p := newTestPiper(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := p.seedProject(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
	// Home mode (as `piper server` runs) so federation directory lists are covered too.
	engine := homeOf(p).router(nil, controlplane.Routing{HomeID: "home-test"}).(*gin.Engine)
	checked := 0
	for _, route := range homeVisibleRoutes(p, engine) {
		if route.Method != http.MethodGet {
			continue
		}
		path := strings.ReplaceAll(route.Path, ":project_id", projectID)
		// Path params other than :project_id need fixture data; SSE routes
		// never finish against a ResponseRecorder.
		if strings.ContainsAny(path, ":*") || strings.HasSuffix(path, "/events") || strings.Contains(path, "stream") {
			continue
		}
		for _, query := range []string{"", "?limit=20&offset=0"} {
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+query, nil))
			if rec.Code != http.StatusOK {
				continue
			}
			checked++
			if bytes.Equal(bytes.TrimSpace(rec.Body.Bytes()), []byte("null")) {
				t.Errorf("GET %s%s returned null; list endpoints must return []", route.Path, query)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no GET routes answered 200 — the walk is not exercising anything")
	}
}

// boundedLists answer an array that has no more rows than what it belongs to
// allows, so they take no query (docs/design/list-queries.md, "Non-goals").
var boundedLists = map[string]string{
	"/api/projects": "the project switcher needs all",
	"/api/projects/{project_id}/agent-tokens":                         "one holder's tokens",
	"/api/projects/{project_id}/notebook-volumes/{id}/notebook-cells": "one notebook",
	"/api/projects/{project_id}/notebooks/{name}/contents":            "one folder",
	"/api/projects/{project_id}/runs/{id}/artifacts":                  "one run",
	"/api/projects/{project_id}/runs/{id}/metrics":                    "has a cursor",
	"/api/projects/{project_id}/runs/{id}/metrics/latest":             "one run",
	"/api/projects/{project_id}/runs/{id}/mlflow-links":               "one run",
	"/api/projects/{project_id}/runs/{id}/steps":                      "one run",
	"/api/system/users/{id}/memberships":                              "one user",
}

// listSorts is the declaration behind each list that is read from a table.
var listSorts = map[string]listsql.List{
	"/api/projects/{project_id}/alert-rules":         listsql.AlertRules,
	"/api/projects/{project_id}/credentials":         listsql.Credentials,
	"/api/projects/{project_id}/members":             listsql.ProjectMembers,
	"/api/projects/{project_id}/mlflow-integrations": listsql.MLflowIntegrations,
	"/api/projects/{project_id}/notebook-executions": listsql.NotebookExecutions,
	"/api/projects/{project_id}/notebook-volumes":    listsql.NotebookVolumes,
	"/api/projects/{project_id}/notebooks":           listsql.Notebooks,
	"/api/projects/{project_id}/notebooks/history":   listsql.NotebookHistory,
	"/api/projects/{project_id}/pipeline-templates":  listsql.Templates,
	"/api/projects/{project_id}/run-requests":        listsql.RunRequests,
	"/api/projects/{project_id}/runs":                listsql.Runs,
	"/api/projects/{project_id}/schedules":           listsql.Schedules,
	"/api/projects/{project_id}/services":            listsql.Services,
	"/api/projects/{project_id}/services/history":    listsql.ServiceHistory,
	"/api/projects/{project_id}/tensorboards":        listsql.TensorBoards,
	"/api/system/federation/audit-events":            listsql.FederationAudit,
	"/api/system/federation/members":                 listsql.FederationMembers,
	"/api/system/users":                              listsql.Users,
}

// TestListsShareOneContract holds every array the API answers to the one query
// of docs/design/list-queries.md: documented, enforced, and with sort names
// that are fields of its rows.
func TestListsShareOneContract(t *testing.T) {
	h := newAgentHome(t)
	_, session := agentUser(t, h.provider, "root", true, map[string]security.ProjectRole{"p1": security.ProjectRoleAdmin})
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	type ref struct {
		Ref string `yaml:"$ref"`
	}
	var spec struct {
		Paths map[string]struct {
			Get struct {
				Parameters []ref
				Responses  map[string]struct {
					Headers map[string]any
					Content map[string]struct {
						Schema struct {
							Type  string
							Items ref
						}
					}
				}
			}
		}
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	schemas := loadOpenAPISchemas(t)
	get := func(path string) *httptest.ResponseRecorder {
		return serveBearer(h.engine, http.MethodGet, strings.ReplaceAll(path, "{project_id}", "p1"), session, "", nil)
	}
	for path, ops := range spec.Paths {
		ok := ops.Get.Responses["200"]
		schema := ok.Content["application/json"].Schema
		if schema.Type != "array" {
			continue
		}
		var params []string
		for _, param := range ops.Get.Parameters {
			params = append(params, param.Ref[strings.LastIndex(param.Ref, "/")+1:])
		}
		listed := true
		for _, name := range []string{"Limit", "Offset", "Search", "Sort"} {
			listed = listed && slices.Contains(params, name)
		}
		if _, bounded := boundedLists[path]; bounded == listed || listed != (ok.Headers["X-Total-Count"] != nil) {
			t.Errorf("%s: takes the list query %v, named as bounded %v; a list takes all of it and sends X-Total-Count", path, listed, bounded)
			continue
		}
		if !listed || strings.Contains(strings.ReplaceAll(path, "{project_id}", ""), "{") {
			continue
		}
		sep := "?"
		if strings.HasSuffix(path, "/runs/metrics/latest") {
			sep = "?experiment=none&"
		}
		if rec := get(path + sep + "limit=200&offset=0&search=nothing-has-this"); rec.Code != http.StatusOK || rec.Header().Get("X-Total-Count") != "0" || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Errorf("GET %s with a search: %d, count %q, %s", path, rec.Code, rec.Header().Get("X-Total-Count"), rec.Body)
		}
		for _, wrong := range []string{"limit=0", "limit=201", "limit=x", "offset=-1", "sort=no-such-field"} {
			if rec := get(path + sep + wrong); rec.Code != http.StatusBadRequest {
				t.Errorf("GET %s?%s: %d, want 400", path, wrong, rec.Code)
			}
		}
		props, _ := (&schemaComparer{schemas: schemas}).properties(map[string]any{"$ref": schema.Items.Ref})
		for name := range listSorts[path].Sort {
			if _, field := props[name]; !field && schema.Items.Ref != "" {
				t.Errorf("%s sorts by %s, which is no field of its rows", path, name)
			}
			if rec := get(path + sep + "sort=-" + name); rec.Code != http.StatusOK {
				t.Errorf("GET %s?sort=-%s: %d %s", path, name, rec.Code, rec.Body)
			}
		}
	}
}
