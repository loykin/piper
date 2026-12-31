package execplane

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/federation"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/rundelete"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/settings"
	"github.com/loykin/piper/internal/statsapi"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
	"github.com/loykin/piper/internal/upload"
)

// schemaUse says which way a schema crosses the API. Response schemas are
// checked for secret fields; request bodies (a login password, credential
// data) carry secrets on purpose. A createdSecretSchema is the 201 body of
// the one create that issues a credential (an agent token): its only
// secret is the top-level "secret" field, shown once.
type schemaUse int

const (
	responseSchema schemaUse = iota
	requestSchema
	createdSecretSchema
)

type schemaBinding struct {
	schema string
	goType reflect.Type
	use    schemaUse
}

func goTypeOf[T any]() reflect.Type { return reflect.TypeOf((*T)(nil)).Elem() }

// openAPISchemaTypes maps every components.schemas entry of
// docs/reference/openapi.yaml to the Go type its handler serializes (a
// response) or decodes (a request). It is the single source of truth the
// schema and secret checks below run on: a new schema needs a row here, and
// the row names the type the handler actually passes to c.JSON or BindJSON.
var openAPISchemaTypes = []schemaBinding{
	// every 4xx/5xx body (internal/httpx/errors.go)
	{"Error", goTypeOf[httpx.ErrorResponse](), responseSchema},
	// capabilities (internal/controlplane/routes_auth.go)
	{"Capabilities", goTypeOf[controlplane.CapabilitiesResponse](), responseSchema},
	// auth (internal/auth/handler.go)
	{"Credentials", goTypeOf[auth.Credentials](), requestSchema},
	{"CreateUserRequest", goTypeOf[auth.CreateUserRequest](), requestSchema},
	{"UpdateUserRequest", goTypeOf[auth.UpdateUserRequest](), requestSchema},
	{"ResetPasswordRequest", goTypeOf[auth.ResetPasswordRequest](), requestSchema},
	{"ChangePasswordRequest", goTypeOf[auth.ChangePasswordRequest](), requestSchema},
	{"RefreshRequest", goTypeOf[auth.RefreshRequest](), requestSchema},
	{"User", goTypeOf[auth.UserView](), responseSchema},
	{"SessionUser", goTypeOf[auth.SessionResponse](), responseSchema},
	{"UserMembership", goTypeOf[auth.UserMembership](), responseSchema},
	// agent tokens (internal/auth/agent_token_handler.go)
	{"AgentToken", goTypeOf[auth.AgentTokenResponse](), responseSchema},
	{"AgentTokenCreated", goTypeOf[auth.AgentTokenCreated](), createdSecretSchema},
	{"CreateAgentTokenRequest", goTypeOf[auth.CreateAgentTokenRequest](), requestSchema},
	{"BootstrapStatus", goTypeOf[auth.BootstrapStatusResponse](), responseSchema},
	// projects and members (internal/project)
	{"ProjectRole", goTypeOf[string](), responseSchema},
	{"ProjectMember", goTypeOf[project.MemberView](), responseSchema},
	{"MemberCandidate", goTypeOf[project.MemberCandidate](), responseSchema},
	{"AddProjectMemberRequest", goTypeOf[project.AddMemberRequest](), requestSchema},
	{"UpdateProjectMemberRequest", goTypeOf[project.UpdateMemberRequest](), requestSchema},
	{"Project", goTypeOf[project.Response](), responseSchema},
	{"CreateProjectRequest", goTypeOf[project.CreateRequest](), requestSchema},
	// federation (internal/federation)
	{"FederationMember", goTypeOf[federation.MemberResponse](), responseSchema},
	{"MemberConnection", goTypeOf[membertunnel.ConnectionState](), responseSchema},
	{"FederationAuditEvent", goTypeOf[federation.AuditEventResponse](), responseSchema},
	// settings to decide by (settings.go) and to read (internal/settings)
	{"SystemSettings", goTypeOf[SystemSettings](), responseSchema},
	{"SettingsSheet", goTypeOf[settings.Sheet](), responseSchema},
	{"SettingsSection", goTypeOf[settings.Section](), responseSchema},
	{"SettingsHealth", goTypeOf[settings.Health](), responseSchema},
	{"SettingsItem", goTypeOf[settings.Item](), responseSchema},
	// uploads (internal/upload)
	{"Upload", goTypeOf[upload.Response](), responseSchema},
	{"UploadDetail", goTypeOf[upload.DetailResponse](), responseSchema},
	{"FileEntry", goTypeOf[FileEntry](), responseSchema},
	{"UploadFile", goTypeOf[upload.File](), responseSchema},
	// credentials (internal/credential)
	{"Credential", goTypeOf[credential.Response](), responseSchema},
	{"CreateCredentialRequest", goTypeOf[credential.CreateRequest](), requestSchema},
	{"RotateCredentialRequest", goTypeOf[credential.RotateRequest](), requestSchema},
	{"PatchCredentialRequest", goTypeOf[credential.PatchRequest](), requestSchema},
	{"TestCredentialRequest", goTypeOf[credential.TestRequest](), requestSchema},
	{"TestCredentialResult", goTypeOf[credential.TestResult](), responseSchema},
	// MLflow (internal/integration/mlflow/handler.go)
	{"MlflowIntegration", goTypeOf[mlflow.IntegrationResponse](), responseSchema},
	{"CreateOrUpdateMlflowIntegrationRequest", goTypeOf[mlflow.IntegrationRequest](), requestSchema},
	{"MlflowIntegrationDetail", goTypeOf[mlflow.IntegrationDetailResponse](), responseSchema},
	{"MlflowConnectionTestResult", goTypeOf[mlflow.ConnectionTestResult](), responseSchema},
	{"MlflowRunLink", goTypeOf[mlflow.RunLinkView](), responseSchema},
	// alert rules (internal/alerting)
	{"AlertRule", goTypeOf[alerting.RuleResponse](), responseSchema},
	{"CreateAlertRuleRequest", goTypeOf[alerting.CreateRequest](), requestSchema},
	{"PatchAlertRuleRequest", goTypeOf[alerting.PatchRequest](), requestSchema},
	// runs (internal/pipeline/run)
	{"SubmitRunRequest", goTypeOf[run.SubmitRequest](), requestSchema},
	{"PatchRunRequest", goTypeOf[run.PatchRequest](), requestSchema},
	{"RunCreated", goTypeOf[run.RunCreatedResponse](), responseSchema},
	{"StepInput", goTypeOf[run.StepInput](), responseSchema},
	{"Run", goTypeOf[run.RunResponse](), responseSchema},
	{"RunDetail", goTypeOf[run.RunDetailResponse](), responseSchema},
	{"RunRetention", goTypeOf[run.Retention](), responseSchema},
	{"Retention", goTypeOf[rundelete.Retention](), responseSchema},
	{"RetentionPass", goTypeOf[rundelete.Deleted](), responseSchema},
	{"RetentionPreview", goTypeOf[run.DueCount](), responseSchema},
	{"PutRetentionRequest", goTypeOf[rundelete.PutRequest](), requestSchema},
	{"RunStatus", goTypeOf[run.RunStatusResponse](), responseSchema},
	{"Step", goTypeOf[run.StepResponse](), responseSchema},
	{"PipelineSummary", goTypeOf[run.PipelineSummaryResponse](), responseSchema},
	{"ExperimentSummary", goTypeOf[run.ExperimentSummaryResponse](), responseSchema},
	{"LogLine", goTypeOf[statsapi.LogLineResponse](), responseSchema},
	{"RunMetric", goTypeOf[run.MetricPointResponse](), responseSchema},
	{"StepArtifacts", goTypeOf[run.StepArtifacts](), responseSchema},
	// schedules (internal/schedule)
	{"Schedule", goTypeOf[schedule.ScheduleResponse](), responseSchema},
	{"CreateScheduleRequest", goTypeOf[schedule.CreateRequest](), requestSchema},
	{"ScheduleCreated", goTypeOf[schedule.CreatedResponse](), responseSchema},
	{"PatchScheduleRequest", goTypeOf[schedule.PatchRequest](), requestSchema},
	{"NextRuns", goTypeOf[schedule.NextRunsResponse](), responseSchema},
	{"BackfillRequest", goTypeOf[schedule.BackfillRequest](), requestSchema},
	{"BackfillResponse", goTypeOf[schedule.BackfillResponse](), responseSchema},
	// histories of notebook servers and services (internal/history)
	{"HistoryEntry", goTypeOf[history.Entry](), responseSchema},
	// services (internal/serving)
	{"Service", goTypeOf[serving.ServiceResponse](), responseSchema},
	{"ServiceHistory", goTypeOf[serving.ServiceHistoryResponse](), responseSchema},
	{"CreateServiceRequest", goTypeOf[serving.CreateRequest](), requestSchema},
	// TensorBoards (internal/tensorboard)
	{"TensorBoard", goTypeOf[tensorboard.Response](), responseSchema},
	{"CreateTensorBoardRequest", goTypeOf[tensorboard.CreateRequest](), requestSchema},
	// pipeline templates (internal/template)
	{"PipelineTemplate", goTypeOf[template.TemplateResponse](), responseSchema},
	{"SubmitPipelineTemplateRequest", goTypeOf[template.SubmitRequest](), requestSchema},
	{"RunPipelineTemplateRequest", goTypeOf[template.RunRequest](), requestSchema},
	{"SweepTrial", goTypeOf[template.SweepTrial](), requestSchema},
	{"SweepRequest", goTypeOf[template.SweepRequest](), requestSchema},
	{"SweepResponse", goTypeOf[template.SweepResponse](), responseSchema},
	{"DeployPipelineTemplateRequest", goTypeOf[template.DeployRequest](), requestSchema},
	// notebooks (internal/notebook)
	{"NotebookServer", goTypeOf[notebook.NotebookServerResponse](), responseSchema},
	{"CreateNotebookRequest", goTypeOf[notebook.CreateRequest](), requestSchema},
	{"NotebookHistory", goTypeOf[notebook.NotebookHistoryResponse](), responseSchema},
	{"NotebookVolume", goTypeOf[notebook.NotebookVolumeResponse](), responseSchema},
	{"NotebookCell", goTypeOf[notebook.NotebookCellResponse](), responseSchema},
	{"NotebookVolumeFiles", goTypeOf[[]string](), responseSchema},
	// notebook contents, executions (internal/notebook/execution)
	{"NotebookContentEntry", goTypeOf[execution.ContentEntryResponse](), responseSchema},
	{"NotebookDocument", goTypeOf[execution.DocumentResponse](), responseSchema},
	{"PutNotebookDocumentRequest", goTypeOf[execution.PutDocumentRequest](), requestSchema},
	{"AgentRunRequest", goTypeOf[runrequest.Response](), responseSchema},
	{"RunTable", goTypeOf[run.Table](), responseSchema},
	{"RunTableColumn", goTypeOf[run.TableColumn](), responseSchema},
	{"MetricDefinition", goTypeOf[pipeline.Metric](), responseSchema},
	{"ExperimentCharts", goTypeOf[experimentchart.Response](), responseSchema},
	{"ExperimentChart", goTypeOf[experimentchart.Chart](), responseSchema},
	{"ExperimentChartLayout", goTypeOf[experimentchart.Layout](), responseSchema},
	{"SaveExperimentChartsRequest", goTypeOf[experimentchart.SaveRequest](), requestSchema},
	{"NotebookExecution", goTypeOf[execution.NotebookExecutionResponse](), responseSchema},
	{"NotebookExecutionCells", goTypeOf[execution.ExecutionCellsResponse](), responseSchema},
	{"NotebookExecutionCell", goTypeOf[execution.ExecutionCellResponse](), responseSchema},
	{"NotebookOutput", goTypeOf[jupyter.Output](), responseSchema},
	{"NotebookExecutionPolicy", goTypeOf[execution.ExecutionPolicy](), responseSchema},
	{"NotebookExecutionPolicyChange", goTypeOf[execution.ExecutionPolicyChange](), requestSchema},
}

// TestOpenAPISchemasMatchGoTypes compares every components.schemas entry
// with the JSON encoding of its Go type, both ways: a Go field the schema
// lacks, a schema property the Go type lacks, a JSON kind that differs, or a
// nested $ref whose Go field is not the type mapped to that schema fails.
func TestOpenAPISchemasMatchGoTypes(t *testing.T) {
	schemas := loadOpenAPISchemas(t)
	bound := map[string]reflect.Type{}
	for _, b := range openAPISchemaTypes {
		if _, dup := bound[b.schema]; dup {
			t.Errorf("openAPISchemaTypes maps %s twice", b.schema)
		}
		bound[b.schema] = b.goType
		if _, ok := schemas[b.schema]; !ok {
			t.Errorf("openAPISchemaTypes maps %s, which docs/reference/openapi.yaml does not define", b.schema)
		}
	}
	var unmapped []string
	for name := range schemas {
		if _, ok := bound[name]; !ok {
			unmapped = append(unmapped, name)
		}
	}
	sort.Strings(unmapped)
	for _, name := range unmapped {
		t.Errorf("schema %s has no Go type in openAPISchemaTypes; add the type its handler serializes", name)
	}

	c := schemaComparer{schemas: schemas, bound: bound}
	for _, b := range openAPISchemaTypes {
		if s, ok := schemas[b.schema]; ok {
			c.compare(b.schema, s, b.goType)
		}
	}
	for _, msg := range c.errs {
		t.Error(msg)
	}
}

// TestOpenAPIResponsesCarryNoSecrets fails when a response type, at any
// depth, has a string-valued JSON field named like a secret (token,
// password, secret, api_key, dsn, …). A response is a dedicated type that
// carries what the UI shows; a secret is reported by a boolean
// (token_set), never by its value. See docs/playbooks/backend/api-conventions.md.
func TestOpenAPIResponsesCarryNoSecrets(t *testing.T) {
	for _, b := range openAPISchemaTypes {
		switch b.use {
		case responseSchema:
			for _, field := range secretFields(b.goType, b.schema, map[reflect.Type]bool{}) {
				t.Errorf("response schema %s: field %s looks like a secret; return a redacted value or a boolean such as <name>_set instead", b.schema, field)
			}
		case createdSecretSchema:
			if fields := secretFields(b.goType, b.schema, map[reflect.Type]bool{}); len(fields) != 1 || fields[0] != b.schema+".secret" {
				t.Errorf("created-secret schema %s: secret fields %v, want only %s.secret", b.schema, fields, b.schema)
			}
		}
	}
	// A created-secret schema answers only the 201 of a POST.
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	type operation struct {
		Responses map[string]struct {
			Content map[string]struct {
				Schema map[string]any `yaml:"schema"`
			} `yaml:"content"`
		} `yaml:"responses"`
	}
	for _, b := range openAPISchemaTypes {
		if b.use != createdSecretSchema {
			continue
		}
		uses := 0
		for path, ops := range spec.Paths {
			for method, node := range ops {
				if method == "parameters" {
					continue
				}
				var op operation
				if err := node.Decode(&op); err != nil {
					t.Fatalf("%s %s: %v", method, path, err)
				}
				for status, resp := range op.Responses {
					for _, content := range resp.Content {
						if !isRefTo(content.Schema, b.schema) {
							continue
						}
						uses++
						if method != "post" || status != "201" {
							t.Errorf("%s %s answers %s with created-secret schema %s; only a POST 201 may", method, path, status, b.schema)
						}
					}
				}
			}
		}
		if uses == 0 {
			t.Errorf("created-secret schema %s answers no operation", b.schema)
		}
	}
}

// TestHistoriesShareHistoryEntry keeps one shape for the common history
// fields: every history schema is HistoryEntry plus its own properties.
func TestHistoriesShareHistoryEntry(t *testing.T) {
	schemas := loadOpenAPISchemas(t)
	for _, name := range []string{"NotebookHistory", "ServiceHistory"} {
		parts, _ := schemas[name]["allOf"].([]any)
		if len(parts) == 0 {
			t.Errorf("%s has no allOf; want $ref HistoryEntry plus its own properties", name)
			continue
		}
		first, _ := parts[0].(map[string]any)
		if !isRefTo(first, "HistoryEntry") {
			t.Errorf("%s allOf[0] = %v, want $ref HistoryEntry", name, parts[0])
		}
	}
}

func loadOpenAPISchemas(t *testing.T) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas map[string]map[string]any `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	return spec.Components.Schemas
}

type schemaComparer struct {
	schemas map[string]map[string]any
	bound   map[string]reflect.Type
	errs    []string
}

func (c *schemaComparer) errorf(format string, args ...any) {
	c.errs = append(c.errs, fmt.Sprintf(format, args...))
}

func isRefTo(s map[string]any, schema string) bool {
	name, ok := refName(s)
	return ok && name == schema
}

func refName(s map[string]any) (string, bool) {
	ref, ok := s["$ref"].(string)
	if !ok {
		return "", false
	}
	return ref[strings.LastIndex(ref, "/")+1:], true
}

// compare checks one schema node against the Go type at path.
func (c *schemaComparer) compare(path string, s map[string]any, goType reflect.Type) {
	goType = derefType(goType)
	if name, ok := refName(s); ok {
		// A nested $ref names another mapped schema; its own row compares
		// the fields, here the Go field must be that row's type.
		want, mapped := c.bound[name]
		if !mapped {
			c.errorf("%s: $ref %s has no Go type in openAPISchemaTypes", path, name)
			return
		}
		if goType != want {
			c.errorf("%s: $ref %s is mapped to %s, but the Go field is %s", path, name, want, goType)
		}
		return
	}

	specKind := c.kind(s)
	goKind := jsonKind(goType)
	if specKind != goKind && goKind != "any" {
		c.errorf("%s: spec type %q, Go %s encodes as %q", path, specKind, goType, goKind)
		return
	}
	switch specKind {
	case "array":
		if items, ok := s["items"].(map[string]any); ok {
			c.compare(path+"[]", items, goType.Elem())
		} else {
			c.errorf("%s: array without items", path)
		}
	case "object":
		props, hasProps := c.properties(s)
		if hasProps {
			if goType.Kind() != reflect.Struct {
				c.errorf("%s: spec lists properties, Go %s is not a struct", path, goType)
				return
			}
			c.compareFields(path, props, goType)
			return
		}
		if addl, ok := s["additionalProperties"].(map[string]any); ok {
			if goType.Kind() != reflect.Map {
				c.errorf("%s: spec has additionalProperties, Go %s is not a map", path, goType)
				return
			}
			c.compare(path+"[*]", addl, goType.Elem())
		}
		// An object with neither is free-form JSON: the kind is all there is to check.
	}
}

func (c *schemaComparer) compareFields(path string, props map[string]map[string]any, goType reflect.Type) {
	fields := jsonFields(goType)
	var names []string
	for name := range fields {
		names = append(names, name)
	}
	for name := range props {
		if _, ok := fields[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		field, inGo := fields[name]
		prop, inSpec := props[name]
		switch {
		case !inSpec:
			c.errorf("%s.%s: Go %s has the field, the schema does not", path, name, goType)
		case !inGo:
			c.errorf("%s.%s: the schema has the property, Go %s does not", path, name, goType)
		default:
			c.compare(path+"."+name, prop, field)
		}
	}
}

// properties returns the object's properties, merging allOf parts; ok is
// false when the schema declares none (free-form or a map).
func (c *schemaComparer) properties(s map[string]any) (map[string]map[string]any, bool) {
	out := map[string]map[string]any{}
	found := false
	if name, ok := refName(s); ok {
		return c.properties(c.schemas[name])
	}
	if parts, ok := s["allOf"].([]any); ok {
		for _, p := range parts {
			if pm, ok := p.(map[string]any); ok {
				if sub, ok := c.properties(pm); ok {
					found = true
					for k, v := range sub {
						out[k] = v
					}
				}
			}
		}
	}
	if props, ok := s["properties"].(map[string]any); ok {
		found = true
		for k, v := range props {
			if vm, ok := v.(map[string]any); ok {
				out[k] = vm
			}
		}
	}
	return out, found
}

// kind is the schema's JSON type without "null".
func (c *schemaComparer) kind(s map[string]any) string {
	if name, ok := refName(s); ok {
		return c.kind(c.schemas[name])
	}
	if _, ok := s["allOf"]; ok {
		return "object"
	}
	switch v := s["type"].(type) {
	case string:
		return v
	case []any:
		for _, k := range v {
			if k != "null" {
				return fmt.Sprint(k)
			}
		}
	}
	if _, ok := s["properties"]; ok {
		return "object"
	}
	return ""
}

var (
	timeType       = reflect.TypeOf(time.Time{})
	rawMessageType = reflect.TypeOf(json.RawMessage{})
)

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// jsonKind is the JSON type encoding/json writes for t.
func jsonKind(t reflect.Type) string {
	t = derefType(t)
	if t == timeType {
		return "string"
	}
	if t == rawMessageType {
		return "any" // written as the JSON it holds
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "string" // base64
		}
		return "array"
	case reflect.Array:
		return "array"
	case reflect.Map, reflect.Struct:
		return "object"
	case reflect.Interface:
		return "any"
	}
	return t.Kind().String()
}

// jsonFields returns the JSON object keys encoding/json writes for struct
// t and each key's Go type: exported fields, json tag names, "-" skipped,
// untagged embedded structs promoted (the shallower field wins).
func jsonFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	depth := map[string]int{}
	var walk func(t reflect.Type, d int)
	walk = func(t reflect.Type, d int) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				if ft := derefType(f.Type); ft.Kind() == reflect.Struct {
					walk(ft, d+1)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			if prev, ok := depth[name]; ok && prev <= d {
				continue
			}
			out[name] = f.Type
			depth[name] = d
		}
	}
	walk(derefType(t), 0)
	return out
}

// secretFields lists the string-valued JSON fields of t, at any depth,
// whose name reads as a secret.
func secretFields(t reflect.Type, path string, seen map[reflect.Type]bool) []string {
	t = derefType(t)
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return secretFields(t.Elem(), path+"[]", seen)
	case reflect.Struct:
	default:
		return nil
	}
	if t == timeType || seen[t] {
		return nil
	}
	seen[t] = true
	var out []string
	fields := jsonFields(t)
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ft := fields[name]
		if secretName(name) && carriesString(ft) {
			out = append(out, path+"."+name)
		}
		out = append(out, secretFields(ft, path+"."+name, seen)...)
	}
	return out
}

// carriesString reports whether a value of t can hold text: a string, bytes,
// or a collection of them. A boolean or a number cannot hold a secret.
func carriesString(t reflect.Type) bool {
	t = derefType(t)
	if t == timeType {
		return false
	}
	switch t.Kind() {
	case reflect.String, reflect.Interface:
		return true
	case reflect.Slice, reflect.Array, reflect.Map:
		return carriesString(t.Elem())
	}
	return false
}

var secretWords = map[string]bool{
	"token": true, "tokens": true,
	"password": true, "passwords": true, "passwd": true,
	"secret": true, "secrets": true,
	"credentials": true,
	"dsn":         true,
	"apikey":      true, "privatekey": true, "accesskey": true, "secretkey": true,
}

var secretPairs = map[[2]string]bool{
	{"api", "key"}: true, {"private", "key"}: true, {"access", "key"}: true, {"secret", "key"}: true,
}

// secretName reports whether a JSON key (snake_case or camelCase) names a
// secret value.
func secretName(name string) bool {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for _, r := range name {
		switch {
		case r == '_' || r == '-':
			flush()
		case unicode.IsUpper(r):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	for i, w := range words {
		if secretWords[w] {
			return true
		}
		if i > 0 && secretPairs[[2]string{words[i-1], w}] {
			return true
		}
	}
	return false
}

// TestOpenAPIBodiesAreComponentSchemas fails when an operation's JSON
// request or response body is declared inline in paths instead of as a
// $ref to components.schemas (or an array of one). Only a component schema
// is mapped to a Go type in openAPISchemaTypes, so an inline body escapes
// the schema and secret checks.
func TestOpenAPIBodiesAreComponentSchemas(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	type media map[string]struct {
		Schema map[string]any `yaml:"schema"`
	}
	type operation struct {
		RequestBody *struct {
			Content media `yaml:"content"`
		} `yaml:"requestBody"`
		Responses map[string]struct {
			Content media `yaml:"content"`
		} `yaml:"responses"`
	}
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for p := range spec.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	check := func(where string, content media) {
		for ct, m := range content {
			if !strings.Contains(ct, "json") {
				continue
			}
			if !componentBody(m.Schema) {
				t.Errorf("%s (%s): body is inline; declare it in components.schemas and $ref it", where, ct)
			}
		}
	}
	for _, p := range paths {
		for method, node := range spec.Paths[p] {
			if method == "parameters" {
				continue
			}
			var op operation
			if err := node.Decode(&op); err != nil {
				t.Fatalf("%s %s: %v", method, p, err)
			}
			if op.RequestBody != nil {
				check(fmt.Sprintf("%s %s request", strings.ToUpper(method), p), op.RequestBody.Content)
			}
			for status, r := range op.Responses {
				check(fmt.Sprintf("%s %s %s response", strings.ToUpper(method), p, status), r.Content)
			}
		}
	}
}

// componentBody reports whether a body schema is a $ref to a component, or
// an array of one.
func componentBody(s map[string]any) bool {
	if _, ok := refName(s); ok {
		return true
	}
	if s["type"] == "array" {
		items, ok := s["items"].(map[string]any)
		if !ok {
			return false
		}
		_, ok = refName(items)
		return ok
	}
	return false
}

// TestOpenAPISchemaTypesAreNotPersistenceModels fails when a type mapped
// to a schema, at any depth, has a field with a db tag: a request or
// response body is a dedicated API type built by its owner's constructor,
// never the row a repository scans into. A persistence model on the wire
// leaks every column that is added later and leaves redaction to each
// handler.
func TestOpenAPISchemaTypesAreNotPersistenceModels(t *testing.T) {
	for _, b := range openAPISchemaTypes {
		for _, field := range dbTaggedFields(b.goType, b.schema, map[reflect.Type]bool{}) {
			t.Errorf("schema %s: %s has a db tag; map the schema to a dedicated API type built from the model", b.schema, field)
		}
	}
}

// TestPersistenceModelsHaveNoJSONTags fails when a struct under internal/
// has a field with both a db and a json tag. A persistence model is never
// shaped for the wire: the API type its owner's constructor builds is, so a
// handler that serializes a model instead gets no snake_case keys to lean on.
func TestPersistenceModelsHaveNoJSONTags(t *testing.T) {
	root := filepath.Join(repoRoot, "internal")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range st.Fields.List {
				if field.Tag == nil {
					continue
				}
				tag := reflect.StructTag(strings.Trim(field.Tag.Value, "`"))
				_, db := tag.Lookup("db")
				_, js := tag.Lookup("json")
				if db && js {
					t.Errorf("%s: %s has a field with db and json tags; drop the json tag and serialize the owner's response type", fset.Position(field.Pos()), spec.Name.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// dbTaggedFields lists the fields with a db tag in t and in every struct
// its JSON encoding reaches.
func dbTaggedFields(t reflect.Type, path string, seen map[reflect.Type]bool) []string {
	t = derefType(t)
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return dbTaggedFields(t.Elem(), path+"[]", seen)
	case reflect.Struct:
	default:
		return nil
	}
	if t == timeType || seen[t] {
		return nil
	}
	seen[t] = true
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if _, ok := f.Tag.Lookup("db"); ok {
			out = append(out, fmt.Sprintf("%s (%s.%s)", path, t, f.Name))
		}
		if f.Tag.Get("json") == "-" || (!f.IsExported() && !f.Anonymous) {
			continue
		}
		out = append(out, dbTaggedFields(f.Type, path+"."+f.Name, seen)...)
	}
	return out
}
