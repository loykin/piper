package execplane

import (
	"encoding/json"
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
