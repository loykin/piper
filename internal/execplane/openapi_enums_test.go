package execplane

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/controlplane"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/experimentchart"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/integration/mlflow"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/membertunnel"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/storage"
	"github.com/loykin/piper/internal/tensorboard"
	"github.com/loykin/piper/internal/workloadlog"
	"gopkg.in/yaml.v3"
)

// openAPIEnumValues names, for every enum in docs/reference/openapi.yaml,
// the Go values the server writes or accepts there. Each row reads the
// values from the Go constants of their owner, never from string literals
// in this file, so a new constant without a spec change (or the reverse)
// fails TestOpenAPIEnumsMatchGo. The key is where the enum is: a schema
// path ("LogLine.stream", "NotebookExecution.error_code") or an operation
// header/parameter ("GET /path header Name").
var openAPIEnumValues = map[string][]string{
	// alert rules (internal/alerting)
	"AlertRule.on":                      strs(alerting.SourceEvent, alerting.SourceMetric),
	"CreateAlertRuleRequest.on":         strs(alerting.SourceEvent, alerting.SourceMetric),
	"PatchAlertRuleRequest.on":          strs(alerting.SourceEvent, alerting.SourceMetric),
	"AlertRule.event_type":              alerting.EventTypes(),
	"CreateAlertRuleRequest.event_type": alerting.EventTypes(),
	"PatchAlertRuleRequest.event_type":  alerting.EventTypes(),
	// Member backends (backends.go, internal/storage, internal/manifest)
	"ArtifactStoreStatus.backend": strs(storage.SchemeFile, storage.SchemeS3, storage.SchemeHTTP, storage.SchemeHTTPS),
	"BackendHealth.state":         strs(BackendHealthy, BackendDegraded, BackendUnreachable),
	"SystemSettings.runtime.type": strs(manifest.RuntimeBaremetal, manifest.RuntimeDocker, manifest.RuntimeK8s),
	"FederationMember.runtime":    strs("", manifest.RuntimeBaremetal, manifest.RuntimeDocker, manifest.RuntimeK8s),
	"MemberConnection":            strs(membertunnel.ConnectionConnected, membertunnel.ConnectionDisconnected, membertunnel.ConnectionNeverConnected),
	"Capabilities.login_mode":     strs(controlplane.LoginModeNone, auth.LoginModePassword, auth.LoginModeRedirect),
	// projects (internal/security)
	"ProjectRole":             projectRoleNames(),
	"Project.membership_role": projectRoleNames(),
	// credentials (internal/credential)
	"Credential.kind":              credentialKinds(),
	"CreateCredentialRequest.kind": credentialKinds(),
	// MLflow (internal/integration/mlflow); v1 accepts only the reference mode
	"MlflowIntegration.artifact_mode":                      strs(mlflow.ArtifactModeReference),
	"CreateOrUpdateMlflowIntegrationRequest.artifact_mode": strs(mlflow.ArtifactModeReference),
	"MlflowRunLink.sync_status": strs(mlflow.SyncStatusPending, mlflow.SyncStatusSyncing, mlflow.SyncStatusSynced,
		mlflow.SyncStatusDegraded, mlflow.SyncStatusDisabled),
	// runs (internal/pipeline/run, internal/workloadlog)
	"Run.status":           runStatuses(),
	"RunStatus.status":     runStatuses(),
	"RunRetention.held_by": strs(run.HeldByKeep, run.HeldByUse, run.HeldByNewest),
	"Run.deletion":         strs(run.DeletionFiles, run.DeletionFilesDone, run.DeletionRun),
	"Step.status": strs(run.StepPending, run.StepRunning, run.StepDone, run.StepFailed, run.StepSkipped,
		run.StepCanceled),
	"LogLine.stream": strs(workloadlog.StreamStdout, workloadlog.StreamStderr, workloadlog.StreamCombined),
	// schedules (internal/schedule)
	"Schedule.schedule_type":     scheduleTypes(),
	"CreateScheduleRequest.type": scheduleTypes(),
	// histories, services
	"HistoryEntry.status": strs(history.StatusStopped, history.StatusFailed),
	"Service.status":      strs(serving.StatusStarting, serving.StatusRunning, serving.StatusStopped, serving.StatusFailed),
	"TensorBoard.status":  strs(tensorboard.StatusStarting, tensorboard.StatusRunning, tensorboard.StatusStopped, tensorboard.StatusFailed),
	// notebooks (internal/notebook)
	"NotebookServer.status": strs(notebook.StatusProvisioning, notebook.StatusStarting, notebook.StatusRunning,
		notebook.StatusStopped, notebook.StatusFailed),
	"NotebookVolume.status": strs(notebook.VolumeStatusBound, notebook.VolumeStatusReleased),
	"GET /api/projects/{project_id}/notebook-volumes/{id}/files header X-Piper-Files-Truncated": strs(
		strconv.FormatBool(true), strconv.FormatBool(false)),
	// notebook contents, executions (internal/notebook/execution)
	"NotebookContentEntry.type":        strs(jupyter.ContentDirectory, jupyter.ContentNotebook, jupyter.ContentFile),
	"NotebookExecutionCells.edit_mode": strs(execution.CellEditAppend, execution.CellEditReplace),
	"ExperimentChart.type":             strs(experimentchart.TypeBars, experimentchart.TypeCurve, experimentchart.TypeScatter, experimentchart.TypeStacked, experimentchart.TypeGrouped, experimentchart.TypePie, experimentchart.TypeLine, experimentchart.TypeHistogram, experimentchart.TypeTable, experimentchart.TypeOutput),
	"ExperimentChart.goal":             strs(pipeline.GoalLowest, pipeline.GoalHighest),
	"RunTableColumn.type":              strs(run.ColumnNumber, run.ColumnTime, run.ColumnText),
	"MetricDefinition.goal":            strs(pipeline.GoalLowest, pipeline.GoalHighest),
	"AgentRunRequest.status": strs(runrequest.StatusAwaitingApproval, runrequest.StatusStarting, runrequest.StatusStarted,
		runrequest.StatusFailed, runrequest.StatusDenied, runrequest.StatusCancelled),
	"NotebookExecution.kind": strs(execution.KindNotebook, execution.KindCell),
	"NotebookExecution.status": strs(execution.StatusAwaitingApproval, execution.StatusQueued, execution.StatusRunning,
		execution.StatusSucceeded, execution.StatusConflicted, execution.StatusFailed, execution.StatusTimedOut,
		execution.StatusCancelling, execution.StatusCancelled),
	"NotebookExecution.error_code": strs(execution.ErrCodeNotebookNotRunning, execution.ErrCodeKernelUnavailable,
		execution.ErrCodeKernelDied, execution.ErrCodeExecutionTimeout, execution.ErrCodeExecutionCancelled,
		execution.ErrCodeContentConflict, execution.ErrCodePathInvalid, execution.ErrCodeOutputTooLarge,
		execution.ErrCodeApprovalRequired, execution.ErrCodeApprovalDenied, execution.ErrCodeRuntimeUnavailable,
		execution.ErrCodeRecoveryUncertain),
	"NotebookExecutionPolicy.mcp_policy": strs(execution.PolicyDisabled, execution.PolicyApprovalRequired,
		execution.PolicyAllowed),
	"NotebookExecutionPolicyChange.mcp_policy": strs(execution.PolicyDisabled, execution.PolicyApprovalRequired,
		execution.PolicyAllowed),
}

func strs[T ~string](values ...T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

func projectRoleNames() []string {
	var out []string
	for _, r := range security.ProjectRoles() {
		out = append(out, r.String())
	}
	return out
}

func credentialKinds() []string {
	return strs(credential.KindGeneric, credential.KindGit, credential.KindS3, credential.KindSlack,
		credential.KindWebhook, credential.KindMlflow)
}

func runStatuses() []string {
	return strs(run.StatusRunning, run.StatusSuccess, run.StatusFailed, run.StatusCanceled)
}

func scheduleTypes() []string {
	return strs(schedule.TypeImmediate, schedule.TypeOnce, schedule.TypeCron)
}

// TestOpenAPIEnumsMatchGo compares every enum in the spec with its Go
// values, both ways: a spec enum with no row, a row with no spec enum, or
// a value on one side only fails.
func TestOpenAPIEnumsMatchGo(t *testing.T) {
	enums := specEnums(t)
	var keys []string
	for k := range enums {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		goValues, ok := openAPIEnumValues[k]
		if !ok {
			t.Errorf("spec enum %s %v has no row in openAPIEnumValues; name the Go constants it comes from", k, enums[k])
			continue
		}
		spec := setOf(enums[k])
		gov := setOf(goValues)
		for v := range gov {
			if !spec[v] {
				t.Errorf("%s: Go has %q, the spec enum does not", k, v)
			}
		}
		for v := range spec {
			if !gov[v] {
				t.Errorf("%s: the spec enum has %q, Go does not", k, v)
			}
		}
	}
	for k := range openAPIEnumValues {
		if _, ok := enums[k]; !ok {
			t.Errorf("openAPIEnumValues has %s, which is not an enum in the spec", k)
		}
	}
}

func setOf(values []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range values {
		out[v] = true
	}
	return out
}

// specEnums returns every enum in the spec by location, without null.
func specEnums(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths      map[string]map[string]any `yaml:"paths"`
		Components struct {
			Schemas map[string]any `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for name, s := range spec.Components.Schemas {
		collectEnums(name, s, out)
	}
	for path, ops := range spec.Paths {
		for method, op := range ops {
			opm, ok := op.(map[string]any)
			if !ok || method == "parameters" {
				continue
			}
			where := strings.ToUpper(method) + " " + path
			if params, ok := opm["parameters"].([]any); ok {
				for _, p := range params {
					if pm, ok := p.(map[string]any); ok && pm["name"] != nil {
						collectEnums(fmt.Sprintf("%s %s %v", where, pm["in"], pm["name"]), pm["schema"], out)
					}
				}
			}
			responses, _ := opm["responses"].(map[string]any)
			for _, r := range responses {
				rm, _ := r.(map[string]any)
				headers, _ := rm["headers"].(map[string]any)
				for h, hv := range headers {
					hm, _ := hv.(map[string]any)
					collectEnums(fmt.Sprintf("%s header %s", where, h), hm["schema"], out)
				}
			}
		}
	}
	return out
}

func collectEnums(path string, node any, out map[string][]string) {
	s, ok := node.(map[string]any)
	if !ok {
		return
	}
	if values, ok := s["enum"].([]any); ok {
		var vs []string
		for _, v := range values {
			if v != nil {
				vs = append(vs, fmt.Sprint(v))
			}
		}
		out[path] = vs
	}
	if props, ok := s["properties"].(map[string]any); ok {
		for name, p := range props {
			collectEnums(path+"."+name, p, out)
		}
	}
	if items, ok := s["items"]; ok {
		collectEnums(path+"[]", items, out)
	}
	if addl, ok := s["additionalProperties"]; ok {
		collectEnums(path+"[*]", addl, out)
	}
	if parts, ok := s["allOf"].([]any); ok {
		for _, p := range parts {
			collectEnums(path, p, out)
		}
	}
}
