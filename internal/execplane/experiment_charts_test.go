package execplane

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/security"
)

// The name of an experiment may hold any character, and each project has its own pages.
func TestExperimentChartsOverHTTP(t *testing.T) {
	member := newTestMember(t, Config{OutputDir: t.TempDir(), Runtime: RuntimeConfig{Type: RuntimeBaremetal}})
	if err := member.CreateProject(t.Context(), "project-1"); err != nil {
		t.Fatal(err)
	}
	const name = "lr / 100% ? 한글"
	call := func(method string, role security.ProjectRole, body string, want int) experimentchart.Response {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/project-1/experiment-charts/"+url.PathEscape(name), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := memberRequestAs(t, member, "alice", role, req)
		if rec.Code != want {
			t.Fatalf("%s = %d, want %d: %s", method, rec.Code, want, rec.Body)
		}
		var out experimentchart.Response
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	const chart = `{"id":"1","type":"scatter","y":["metric:fit/loss"],"x":"param:fit/lr","layout":{"x":0,"y":0,"w":6,"h":9}}`
	call(http.MethodGet, security.ProjectRoleViewer, "", http.StatusNotFound)
	call(http.MethodPut, security.ProjectRoleViewer, `{"charts":[`+chart+`]}`, http.StatusForbidden)
	first := call(http.MethodPut, security.ProjectRoleMember, `{"charts":[`+chart+`]}`, http.StatusOK)
	if b, err := member.repos.ExperimentChart.Get(t.Context(), "project-1", name); err != nil || b == nil {
		t.Fatalf("stored under its name = %v, %v", b, err)
	}
	if got := call(http.MethodGet, security.ProjectRoleViewer, "", http.StatusOK); len(got.Charts) != 1 || got.Charts[0].X != "param:fit/lr" || got.Revision != first.Revision || got.UpdatedBy != "alice" {
		t.Errorf("get = %+v", got)
	}
	call(http.MethodPut, security.ProjectRoleMember, `{"charts":[]}`, http.StatusConflict)
	call(http.MethodPut, security.ProjectRoleMember, fmt.Sprintf(`{"charts":[],"revision":%q}`, first.Revision), http.StatusOK)
	call(http.MethodPut, security.ProjectRoleMember, fmt.Sprintf(`{"charts":[],"revision":%q}`, first.Revision), http.StatusConflict)
	// A description alone leaves the default charts; none at all is something else.
	second := call(http.MethodGet, security.ProjectRoleViewer, "", http.StatusOK)
	if second.Charts == nil {
		t.Error("no charts were stored as the default ones")
	}
	call(http.MethodPut, security.ProjectRoleMember, fmt.Sprintf(`{"description":" 왜 이 실험을 했나\n두 줄 ","revision":%q}`, second.Revision), http.StatusOK)
	if got := call(http.MethodGet, security.ProjectRoleViewer, "", http.StatusOK); got.Charts != nil || got.Description != "왜 이 실험을 했나\n두 줄" {
		t.Errorf("only a description = %+v", got)
	}
}
