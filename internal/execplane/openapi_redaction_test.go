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

// plantedSecret is a value redact.String removes; plantedYAML carries it
// the way a user writes a secret into a spec.
const (
	plantedSecret = "hunter2-planted-secret"
	plantedYAML   = "env:\n  password: " + plantedSecret + "\n"
)

// yamlResponseConstructors builds each response type that carries a YAML
// document from a model holding plantedYAML, through the type's one
// constructor. A response type with a YAML field (a string named yaml or
// *_yaml) needs a row here: TestResponseYAMLIsRedacted fails until it has
// one, and then fails if the constructor sends the YAML out unredacted.
var yamlResponseConstructors = map[reflect.Type]func() any{
	goTypeOf[run.RunResponse](): func() any {
		return run.NewRunResponse(&run.Run{PipelineYAML: plantedYAML})
	},
	goTypeOf[schedule.ScheduleResponse](): func() any {
		return schedule.NewScheduleResponse(&schedule.Schedule{PipelineYAML: plantedYAML})
	},
	goTypeOf[serving.ServiceResponse](): func() any {
		return serving.NewServiceResponse(&serving.Service{YAML: plantedYAML})
	},
	goTypeOf[history.Entry](): func() any {
		return history.NewEntry(history.Record{YAML: plantedYAML})
	},
	goTypeOf[template.TemplateResponse](): func() any {
		return template.NewTemplateResponse(&template.Template{YAML: plantedYAML})
	},
	goTypeOf[notebook.NotebookServerResponse](): func() any {
		return notebook.NewNotebookServerResponse(&notebook.NotebookServer{YAML: plantedYAML})
	},
}

// TestResponseYAMLIsRedacted holds one redaction rule for every YAML in a
// response: the response type's constructor applies redact.String, and a
// handler never decides it. It finds every struct reachable from a response
// schema's Go type that has a YAML field, requires a constructor row for
// it, and fails when that constructor's JSON carries the planted secret.
func TestResponseYAMLIsRedacted(t *testing.T) {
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
	for typ, field := range holders {
		build, ok := yamlResponseConstructors[typ]
		if !ok {
			t.Errorf("%s.%s carries YAML: add a yamlResponseConstructors row that builds it through its constructor", typ, field)
			continue
		}
		resp := build()
		if got := derefType(reflect.TypeOf(resp)); got != typ {
			t.Errorf("yamlResponseConstructors[%s] builds %s", typ, got)
			continue
		}
		body, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), plantedSecret) {
			t.Errorf("%s answers the YAML unredacted: %s; apply redact.String in its constructor", typ, body)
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
