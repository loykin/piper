package listsql

// same declares sort names that are columns.
func same(names ...string) map[string]string {
	out := make(map[string]string, len(names))
	for _, name := range names {
		out[name] = name
	}
	return out
}

const newest = "created_at DESC, "

// ended is the sort names of both histories, whose rows name a run of a
// notebook or a service by its start and end.
var ended = map[string]string{"name": "name", "status": "status", "started_at": "deployed_at", "ended_at": "stopped_at"}

var (
	Runs = List{From: "runs", Search: []string{"name", "pipeline_name", "id"},
		Sort: same("started_at", "pipeline_name", "name", "status", "id"), Order: "started_at DESC, id DESC", Key: "id"}
	Templates = List{From: "pipeline_templates", Search: []string{"name", "description"},
		Sort: same("name", "version", "created_at"), Order: newest + "id DESC", Key: "id"}
	Schedules = List{From: "schedules", Search: []string{"name"},
		Sort: same("name", "next_run_at", "last_run_at", "max_runs"), Order: newest + "id DESC", Key: "id"}
	Services = List{From: "services", Search: []string{"name"},
		Sort: same("name", "status", "artifact", "namespace", "updated_at"), Order: newest + "name", Key: "name"}
	ServiceHistory = List{From: "service_history", Search: []string{"name"},
		Sort: ended, Order: "stopped_at DESC, id DESC", Key: "id"}
	TensorBoards = List{From: "tensorboards", Search: []string{"name"},
		Sort: same("name", "status", "run_id", "artifact", "updated_at"), Order: newest + "name", Key: "name"}
	Notebooks = List{From: "notebook_servers", Search: []string{"name"},
		Sort: same("name", "status"), Order: newest + "name", Key: "name"}
	NotebookHistory = List{From: "notebook_history", Search: []string{"name"},
		Sort: ended, Order: "stopped_at DESC, id DESC", Key: "id"}
	NotebookVolumes = List{From: "notebook_volumes", Search: []string{"label", "id"},
		Sort: same("label", "id", "status", "created_at"), Order: newest + "id DESC", Key: "id"}
	NotebookExecutions = List{From: "notebook_executions", Search: []string{"notebook_name", "notebook_path"},
		Sort: same("notebook_name", "notebook_path", "status", "queued_at"), Order: "queued_at DESC, id DESC", Key: "id"}
	RunRequests = List{From: "run_requests", Search: []string{"template_name", "experiment"},
		Sort: same("template_name", "experiment", "status", "created_at"), Order: newest + "id", Key: "id"}
	AlertRules = List{From: "alert_rules", Search: []string{"name"},
		Sort: same("name", "cooldown_seconds", "last_success_at"), Order: newest + "id DESC", Key: "id"}
	Credentials = List{From: "credentials", Search: []string{"name"},
		Sort: same("name", "kind", "endpoint", "last_used_at", "updated_at"), Order: "name", Key: "name"}
	MLflowIntegrations = List{From: "mlflow_integrations", Search: []string{"name"},
		Sort: same("name", "tracking_uri"), Order: "name, id", Key: "id"}

	Users = List{From: "users", Search: []string{"username"},
		Sort: same("username", "system_admin", "disabled"), Order: "pending DESC, " + newest + "id", Key: "id"}
	ProjectMembers = List{From: "project_members m LEFT JOIN users u ON u.id=m.user_id", Search: []string{"u.username"},
		Sort:  map[string]string{"username": "u.username", "role": "m.role"},
		Order: "m.user_id", Key: "m.user_id"}
	FederationMembers = List{From: "federation_members", Search: []string{"id"},
		Sort: same("id", "enabled"), Order: "enabled DESC, id", Key: "id"}
	FederationAudit = List{From: "federation_audit_events", Search: []string{"type", "member_id", "project_id"},
		Sort: same("type", "created_at"), Order: newest + "id DESC", Key: "id"}
)

// Columns that name what a row points to, "" for what is gone.
const (
	RunNames      = `COALESCE((SELECT s.name FROM schedules s WHERE s.project_id=runs.project_id AND s.id=runs.schedule_id), '') AS schedule_name`
	ScheduleNames = `COALESCE((SELECT t.name FROM pipeline_templates t WHERE t.project_id=schedules.project_id AND t.id=schedules.template_version_id), '') AS template_name,
		COALESCE((SELECT t.version FROM pipeline_templates t WHERE t.project_id=schedules.project_id AND t.id=schedules.template_version_id), 0) AS template_version`
	// TemplateVersions is how many versions the name of a template has.
	TemplateVersions = `(SELECT COUNT(*) FROM pipeline_templates v WHERE v.project_id=pipeline_templates.project_id AND v.name=pipeline_templates.name) AS versions`
)

// TemplatesWhere is the versions of the template name, "" for any; latest is
// only the newest of each name.
func TemplatesWhere(projectID, name string, latest bool) Where {
	where := InProject(projectID).Equal("name", name)
	if latest {
		where = where.And("version=(SELECT MAX(v.version) FROM pipeline_templates v WHERE v.project_id=pipeline_templates.project_id AND v.name=pipeline_templates.name)")
	}
	return where
}

// LastByPerson selects the id of the last version a person saved before one.
const LastByPerson = `SELECT id FROM pipeline_templates WHERE project_id=? AND name=? AND client_id='' AND id<>? AND created_at<? ORDER BY created_at DESC, id DESC LIMIT 1`

// Experiments groups the runs of a project by their experiment. latest is the
// SQL of a group's last start as text, which each database writes in its way.
func Experiments(projectID, pipelineName, latest string) (List, Where) {
	inner := InProject(projectID).And("experiment<>''").Equal("pipeline_name", pipelineName)
	from := `(SELECT experiment AS name, COUNT(*) AS runs,
		SUM(CASE WHEN status='success' THEN 1 ELSE 0 END) AS success,
		SUM(CASE WHEN status='failed' THEN 1 ELSE 0 END) AS failed,
		SUM(CASE WHEN status='running' THEN 1 ELSE 0 END) AS running,
		` + latest + ` AS latest
		FROM runs` + inner.sql() + ` GROUP BY experiment) experiments`
	return List{From: from, Search: []string{"name"},
		Sort: same("name", "runs", "success", "failed", "running", "latest"), Order: "latest DESC, name", Key: "name"}, Where{from: inner.args}
}

// Pipelines is the names of the pipelines, or of the one called name, that have
// runs with status, "" for any, and the last start of one.
func Pipelines(projectID, name, status, latest string) (List, Where) {
	inner := InProject(projectID).Equal("pipeline_name", name).Equal("status", status)
	from := "(SELECT pipeline_name AS name, " + latest + " AS latest FROM runs" + inner.sql() + " GROUP BY pipeline_name) pipelines"
	return List{From: from, Search: []string{"name"}, Sort: same("name", "latest"), Order: "name", Key: "name"}, Where{from: inner.args}
}
