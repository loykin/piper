package execplane

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

// plantedYAML is a definition with a secret written inline, the way a user
// may write one. A response returns it as stored, secret included.
const plantedYAML = "env:\n  password: hunter2-planted-secret\n  token: abc123\n"

// yamlResponseConstructors builds each response type that carries a YAML
// document from a model holding plantedYAML, through the type's one
// constructor, and returns the YAML fields of the result. A response type
// with a YAML field (a string named yaml or *_yaml) needs a row here:
// TestResponseYAMLIsAsStored fails until it has one, and then fails if the
// constructor changes the YAML.
var yamlResponseConstructors = map[reflect.Type]func() (any, []string){
	goTypeOf[run.RunResponse](): func() (any, []string) {
		r := run.NewRunResponse(&run.Run{PipelineYAML: plantedYAML, ParamsJSON: plantedYAML})
		return r, []string{r.PipelineYAML, r.ParamsJSON}
	},
	goTypeOf[schedule.ScheduleResponse](): func() (any, []string) {
		r := schedule.NewScheduleResponse(&schedule.Schedule{PipelineYAML: plantedYAML, ParamsJSON: plantedYAML})
		return r, []string{r.PipelineYAML, r.ParamsJSON}
	},
	goTypeOf[serving.ServiceResponse](): func() (any, []string) {
		r := serving.NewServiceResponse(&serving.Service{YAML: plantedYAML})
		return r, []string{r.YAML}
	},
	goTypeOf[tensorboard.Response](): func() (any, []string) {
		r := tensorboard.NewResponse(&tensorboard.TensorBoard{YAML: plantedYAML})
		return r, []string{r.YAML}
	},
	goTypeOf[history.Entry](): func() (any, []string) {
		r := history.NewEntry(history.Record{YAML: plantedYAML})
		return r, []string{r.YAML}
	},
	goTypeOf[template.TemplateResponse](): func() (any, []string) {
		r := template.NewTemplateResponse(&template.Template{YAML: plantedYAML})
		return r, []string{r.YAML}
	},
	goTypeOf[notebook.NotebookServerResponse](): func() (any, []string) {
		r := notebook.NewNotebookServerResponse(&notebook.NotebookServer{YAML: plantedYAML})
		return r, []string{r.YAML}
	},
}

// TestResponseYAMLIsAsStored holds one rule for every definition in a
// response: it goes out exactly as stored, so what a user opens and saves
// again round-trips (docs/decisions/0012). Secrets belong in credentialRef,
// not in the YAML; redaction is for runtime output only. The test finds
// every struct reachable from a response schema's Go type that has a YAML
// field, requires a constructor row for it, and fails unless each YAML
// field the constructor fills, and the JSON it encodes to, carries
// plantedYAML byte for byte.
func TestResponseYAMLIsAsStored(t *testing.T) {
	holders := map[reflect.Type]string{}
	seen := map[reflect.Type]bool{}
	for _, b := range openAPISchemaTypes {
		if b.use != requestSchema {
			collectYAMLHolders(b.goType, holders, seen)
		}
	}
	if len(holders) == 0 {
		t.Fatal("no response type with a YAML field found; the walk is broken")
	}
	var names []string
	for typ := range holders {
		names = append(names, typ.String())
	}
	sort.Strings(names)
	wantJSON, err := json.Marshal(plantedYAML)
	if err != nil {
		t.Fatal(err)
	}
	for typ, field := range holders {
		build, ok := yamlResponseConstructors[typ]
		if !ok {
			t.Errorf("%s.%s carries YAML: add a yamlResponseConstructors row that builds it through its constructor", typ, field)
			continue
		}
		resp, fields := build()
		if got := derefType(reflect.TypeOf(resp)); got != typ {
			t.Errorf("yamlResponseConstructors[%s] builds %s", typ, got)
			continue
		}
		for _, got := range fields {
			if got != plantedYAML {
				t.Errorf("%s changes the stored YAML: got %q, want %q; return definitions as stored", typ, got, plantedYAML)
			}
		}
		body, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), string(wantJSON)) {
			t.Errorf("%s does not encode the stored YAML: %s", typ, body)
		}
	}
	for typ := range yamlResponseConstructors {
		if _, ok := holders[typ]; !ok {
			t.Errorf("yamlResponseConstructors has %s, which no response schema reaches with a YAML field; drop the row", typ)
		}
	}
	t.Logf("YAML-bearing response types: %v", names)
}

// collectYAMLHolders records each struct type reachable from t that
// declares a string JSON field named yaml or *_yaml. An untagged embedded
// struct is its own holder (history.Entry inside the history responses).
func collectYAMLHolders(t reflect.Type, holders map[reflect.Type]string, seen map[reflect.Type]bool) {
	t = derefType(t)
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		collectYAMLHolders(t.Elem(), holders, seen)
		return
	case reflect.Struct:
	default:
		return
	}
	if t == timeType || seen[t] {
		return
	}
	seen[t] = true
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			collectYAMLHolders(f.Type, holders, seen)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if (name == "yaml" || strings.HasSuffix(name, "_yaml")) && carriesString(f.Type) {
			holders[t] = name
		}
		collectYAMLHolders(f.Type, holders, seen)
	}
}

// submittedYAML has what a re-encoder loses: comments, a literal block with
// its final newline, keys out of the usual order, odd quoting and spacing,
// and blank lines at both ends.
const submittedYAML = `
# nightly training
kind: Pipeline
apiVersion:   piper/v1

spec:
  steps:
  - run:
      command:
      - sh
      - -c
      - |
        # inside the script
        echo "one"   # two

        echo three
    name: 'train'   # the only step
metadata: { name: "as-stored" }

`

// TestSubmittedTemplateReadsBackByteForByte follows a template from submit to
// every place its text comes back: the created version, the version read and
// listed, and the run started from it. The version number is on the rows, not
// in the text. A version the author wrote is that version's number.
func TestSubmittedTemplateReadsBackByteForByte(t *testing.T) {
	const projectID = "project-1"
	p := newTestPiper(t, Config{OutputDir: t.TempDir()})
	p.queue.SetBackend(nil)
	if err := p.seedProject(t.Context(), projectID); err != nil {
		t.Fatal(err)
	}
	router := p.Handler(nil)
	call := func(method, path string, body, out any, want int) string {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/projects/"+projectID+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Body.String()
	}
	submit := func(yaml string, wantVersion int) template.TemplateResponse {
		t.Helper()
		var created, read template.TemplateResponse
		call(http.MethodPost, "/pipeline-templates", template.SubmitRequest{YAML: yaml}, &created, http.StatusCreated)
		call(http.MethodGet, "/pipeline-templates/"+created.ID, nil, &read, http.StatusOK)
		for from, got := range map[string]template.TemplateResponse{"created": created, "read": read} {
			if got.YAML != yaml {
				t.Fatalf("%s yaml:\n%q\nsubmitted:\n%q", from, got.YAML, yaml)
			}
			if got.Version != wantVersion {
				t.Fatalf("%s version = %d, want %d", from, got.Version, wantVersion)
			}
		}
		return created
	}

	submit(submittedYAML, 1)
	second := submit(submittedYAML, 2) // the text read back submits as a new version

	var started run.RunCreatedResponse
	call(http.MethodPost, "/pipeline-templates/"+second.ID+"/run", template.RunRequest{}, &started, http.StatusCreated)
	r, err := p.repos.Run.Get(t.Context(), projectID, started.RunID)
	if err != nil || r == nil {
		t.Fatalf("run = %v, %v", r, err)
	}
	if got := run.NewRunResponse(r); got.PipelineYAML != submittedYAML || got.PipelineVersion != 2 {
		t.Fatalf("run version = %d, yaml = %q; want 2 and the submitted text", got.PipelineVersion, got.PipelineYAML)
	}

	own := strings.Replace(submittedYAML, `name: "as-stored"`, `name: "as-stored", version: 7`, 1)
	submit(own, 7)
	refused := call(http.MethodPost, "/pipeline-templates", template.SubmitRequest{YAML: own}, nil, http.StatusConflict)
	if !strings.Contains(refused, "metadata.version") {
		t.Fatalf("conflict = %s, want it to name metadata.version", refused)
	}

	// The text the author versioned is a raw run's version too.
	call(http.MethodPost, "/runs", map[string]string{"yaml": own}, &started, http.StatusCreated)
	if r, err := p.repos.Run.Get(t.Context(), projectID, started.RunID); err != nil || r == nil || r.PipelineVersion != 7 || r.PipelineYAML != own {
		t.Fatalf("raw run = %+v, %v; want version 7 and the submitted text", r, err)
	}
}
