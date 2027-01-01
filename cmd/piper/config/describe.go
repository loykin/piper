package config

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/loykin/piper/internal/execplane"
	"github.com/loykin/piper/internal/settings"
)

// mask stands for a secret in a printed config.
const mask = "******"

// kind is how the value of a key is shown.
type kind int

const (
	plain    kind = iota // text, a number, yes or no, a list, a duration, by its type
	period               // a duration after which something is deleted, 0 is never
	size                 // bytes
	secret               // only whether it is set
	address              // a URL that may carry a password
	names                // a map to secrets: its keys
	unlisted             // not shown, for the reason in label
)

// described is one key of the file on System > Settings.
type described struct {
	key, section, label string
	kind                kind
	// empty is what no value means.
	empty string
	// runtime: only this kind of runtime reads it. member: only a Member does.
	runtime string
	member  bool
}

// Every key of RootConfig is here; TestEveryKeyIsDescribed fails for one that
// is not. Whose it is, the Home's or a Member's, follows from ExecutionPlaneKeys
// and ControlPlaneKeys.
var descriptions = []described{
	{key: "version", kind: unlisted, label: "the format of the file, not a setting"},

	{key: "deployment.mode", section: server, label: "Mode", empty: "home"},
	{key: "deployment.member_id", section: server, label: "Member ID", empty: "From the host's name", member: true},
	{key: "home.id", section: server, label: "Home ID"},
	{key: "home.url", section: server, label: "Home Address", kind: address, member: true},
	{key: "home.enrollment_token", section: server, label: "Enrollment Token", kind: secret, member: true},
	{key: "home.ca_file", section: server, label: "CA File of the Home", member: true},
	{key: "server.http_addr", section: server, label: "Listens On", empty: DefaultHTTPAddr},
	{key: "server.tls.enabled", section: server, label: "TLS"},
	{key: "server.tls.cert_file", section: server, label: "Certificate"},
	{key: "server.tls.key_file", section: server, label: "Key of the Certificate"},
	{key: "server.data_dir", section: server, label: "Data Folder"},
	{key: "server.metrics_token", section: server, label: "Token for /metrics", kind: secret},
	{key: "log.level", section: server, label: "Log Level"},
	{key: "log.format", section: server, label: "Log Format"},

	{key: "server.auth_signing_key", section: "Sign-In", label: "Signing Key", kind: secret},
	{key: "server.disable_sign_up", section: "Sign-In", label: "Sign-Up Disabled"},
	{key: "server.allow_insecure_trusted_mode", section: "Sign-In", label: "Trusted Mode Allowed (No Sign-In)"},

	{key: "home.tunnel_addr", section: "Members", label: "Tunnel Listens On", empty: "Off"},
	{key: "home.members", section: "Members", label: "Members", kind: names, empty: "None"},
	{key: "home.allow_insecure_tunnel", section: "Members", label: "Tunnel Without TLS"},

	{key: "runtime.type", section: run, label: "Kind", empty: "None"},
	{key: "runtime.workload_addr", section: run, label: "Listens for Workloads On"},
	{key: "runtime.workload_url", section: run, label: "Address for Workloads", kind: address},
	{key: "runtime.namespaces", section: run, label: "Namespaces", runtime: RuntimeK8s},
	{key: "runtime.in_cluster", section: run, label: "Runs in the Cluster", runtime: RuntimeK8s},
	{key: "runtime.kubeconfig", section: run, label: "Kubeconfig", runtime: RuntimeK8s},
	{key: "runtime.pipeline_runner.image", section: run, label: "Runner Image", empty: "The image of this version", runtime: RuntimeK8s},
	{key: "runtime.pipeline_runner.image_pull_policy", section: run, label: "Runner Image Pull Policy", empty: "The cluster's default", runtime: RuntimeK8s},
	// It can hold environment variables, so only that there is one.
	{key: "runtime.pod_template", section: run, label: "Default Pod Template", kind: secret, runtime: RuntimeK8s},
	{key: "runtime.docker.network", section: run, label: "Docker Network", empty: "Docker's default", runtime: RuntimeDocker},
	{key: "runtime.docker.concurrency", section: run, label: "Steps at a Time", empty: strconv.Itoa(execplane.DefaultHostConcurrency), runtime: RuntimeDocker},
	{key: "runtime.baremetal.meta_dir", section: run, label: "Folder for Process Records", empty: "In the data folder", runtime: RuntimeBaremetal},
	{key: "runtime.baremetal.concurrency", section: run, label: "Steps at a Time", empty: strconv.Itoa(execplane.DefaultHostConcurrency), runtime: RuntimeBaremetal},

	{key: "storage.url", section: settings.ArtifactStore, label: "Store", kind: address, empty: "Built in"},
	{key: "storage.token", section: settings.ArtifactStore, label: "Token", kind: secret},
	{key: "storage.credentialRef", section: settings.ArtifactStore, label: "Credential"},

	{key: "stats.metrics.url", section: settings.Metrics, label: "Store", kind: address, empty: "The database"},
	{key: "stats.metrics.credential_ref", section: settings.Metrics, label: "Credential"},
	{key: "stats.metrics.retention", section: settings.Metrics, label: "Deleted After", kind: period},
	{key: "stats.metrics.manage_retention", section: settings.Metrics, label: "Piper Deletes in the External Store"},
	{key: "stats.spool.dir", section: settings.Metrics, label: "Folder for Unsent Metrics", empty: "In the data folder"},
	{key: "stats.spool.max_bytes", section: settings.Metrics, label: "Limit of Unsent Metrics", kind: size},

	{key: "server.db.execution.driver", section: settings.Database, label: "Driver", empty: "sqlite"},
	{key: "server.db.execution.path", section: settings.Database, label: "Path", empty: "In the data folder"},
	{key: "server.db.execution.dsn", section: settings.Database, label: "Connection String", kind: secret},
	{key: "server.db.control.driver", section: settings.Database, label: "Driver", empty: "sqlite"},
	{key: "server.db.control.path", section: settings.Database, label: "Path", empty: "In the data folder"},
	{key: "server.db.control.dsn", section: settings.Database, label: "Connection String", kind: secret},

	{key: "server.retention.artifact_ttl", section: settings.OldData, label: "Files of a Run Deleted After", kind: period},
	{key: "server.retention.run_ttl", section: settings.OldData, label: "All of a Run Deleted After", kind: period},
	{key: "server.retention.record_ttl", section: settings.OldData, label: "Records Deleted After", kind: period},
	{key: "runtime.baremetal.prepared_ttl", section: settings.OldData, label: "Prepared Folders Deleted After", kind: period, runtime: RuntimeBaremetal},
	{key: "server.retention.audit_ttl", section: settings.OldData, label: "Sign-Ins and Federation Events Deleted After", kind: period},

	{key: "notebook.notebooks_root", section: "Notebooks", label: "Folder"},
	{key: "notebook.port_range", section: "Notebooks", label: "Ports"},
	{key: "notebook_execution.mcp_policy", section: "Notebooks", label: "AI Agents Run Cells"},
	{key: "notebook_execution.max_running_per_notebook", section: "Notebooks", label: "Executions at a Time in a Notebook"},
	{key: "notebook_execution.max_queued_per_project", section: "Notebooks", label: "Waiting Executions of a Project"},
	{key: "notebook_execution.cell_timeout", section: "Notebooks", label: "Time Limit of a Cell"},
	{key: "notebook_execution.execution_timeout", section: "Notebooks", label: "Time Limit of an Execution"},
	{key: "notebook_execution.inline_output_bytes", section: "Notebooks", label: "Output Kept in the Database", kind: size},
	{key: "notebook_execution.file_read_bytes", section: "Notebooks", label: "Largest File Read", kind: size},

	{key: "server.schedule.misfire_policy", section: "Schedules", label: "Runs Missed While Stopped"},
	{key: "server.schedule.misfire_grace_period", section: "Schedules", label: "Late by at Most"},

	{key: "integrations.mlflow.enabled", section: "MLflow", label: "Sends to MLflow"},
	{key: "integrations.mlflow.dispatcher_concurrency", section: "MLflow", label: "Requests at a Time"},
	{key: "integrations.mlflow.batch_size", section: "MLflow", label: "Events at a Time"},
	{key: "integrations.mlflow.request_timeout", section: "MLflow", label: "Time Limit of a Request"},
	{key: "integrations.mlflow.max_attempts_before_dead", section: "MLflow", label: "Attempts"},
	{key: "integrations.mlflow.lease_duration", section: "MLflow", label: "Lease of an Event"},
	{key: "integrations.mlflow.poll_interval", section: "MLflow", label: "Looks for Events Every"},

	{key: "outbound.allow_http", section: "Addresses Users Enter", label: "HTTP Allowed"},
	{key: "outbound.trusted_hosts", section: "Addresses Users Enter", label: "Internal Hosts Allowed", empty: "None"},
	{key: "outbound.trusted_cidrs", section: "Addresses Users Enter", label: "Internal Networks Allowed", empty: "None"},

	{key: "mcp.allowed_origins", section: "AI Agents", label: "Web Pages Allowed", empty: "None"},
	{key: "mcp.allowed_hosts", section: "AI Agents", label: "Hosts Allowed", empty: "Any"},
	{key: "mcp.session_ttl", section: "AI Agents", label: "A Session Ends After"},

	{key: "server.workload_key", section: "Keys", label: "Key for Workloads", kind: secret},
	{key: "server.secret_encryption_key", section: "Keys", label: "Key for Stored Credentials", kind: secret},
	{key: "server.allow_insecure_dev_key", section: "Keys", label: "Development Key Allowed"},
}

const (
	server = "Server"
	run    = "Runtime"
)

func isUnder(key string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return key == p || strings.HasPrefix(key, p+".") })
}

// Describe is what is configured, in the two planes of this process. What both
// read is told once: by the Home, or by the Member that has no Home here.
func Describe(c RootConfig, sources map[string]string) (control, execution settings.Sheet) {
	member := c.Deployment.Mode == DeploymentModeMember
	for _, d := range descriptions {
		if d.kind == unlisted || d.member && !member || d.runtime != "" && d.runtime != c.Runtime.Type {
			continue
		}
		sheet := &control
		if isUnder(d.key, ExecutionPlaneKeys) || member {
			sheet = &execution
		}
		if isUnder(d.key, ControlPlaneKeys) && member || isUnder(d.key, ExecutionPlaneKeys) && c.Runtime.Type == "" {
			continue // refused there
		}
		v, _ := lookup(reflect.ValueOf(c), d.key)
		item := d.item(v)
		item.Key = d.key
		item.Default = cmp.Or(sources[d.key], "default") == "default"
		item.Always = d.kind == period || d.key == "runtime.type"
		if d.key == "runtime.pod_template" {
			item.Default = len(c.Runtime.PodTemplate) == 0
		}
		if d.kind == secret && item.Default && !v.IsZero() {
			item.Value = settings.Text(d.label, "Made by Piper").Value
		}
		sheet.Add(d.section, item)
	}
	return control, execution
}

func (d described) item(v reflect.Value) settings.Item {
	unset := !v.IsValid() || v.IsZero()
	switch d.kind {
	case secret:
		return settings.Secret(d.label, !unset)
	case period:
		if unset {
			return settings.Period(d.label, 0)
		}
		return settings.Period(d.label, time.Duration(v.Int()))
	}
	if unset && d.empty != "" {
		return settings.Text(d.label, d.empty)
	}
	if !v.IsValid() {
		return settings.Text(d.label, "")
	}
	switch d.kind {
	case size:
		return settings.Bytes(d.label, v.Int())
	case address:
		return settings.Address(d.label, v.String())
	case names:
		keys := make([]string, 0, v.Len())
		for _, k := range v.MapKeys() {
			keys = append(keys, k.String())
		}
		slices.Sort(keys)
		return settings.List(d.label, keys)
	}
	switch x := v.Interface().(type) {
	case time.Duration:
		return settings.Duration(d.label, x)
	case bool:
		return settings.Flag(d.label, x)
	case []string:
		return settings.List(d.label, x)
	default:
		return settings.Text(d.label, fmt.Sprint(x))
	}
}

// lookup finds the value of a key; not ok below a block that is not set.
func lookup(v reflect.Value, key string) (reflect.Value, bool) {
	for part := range strings.SplitSeq(key, ".") {
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		field := slices.IndexFunc(reflect.VisibleFields(v.Type()), func(f reflect.StructField) bool {
			return strings.Split(f.Tag.Get("yaml"), ",")[0] == part
		})
		if field < 0 {
			panic("config: no key " + key)
		}
		v = v.Field(field)
	}
	return v, true
}

// Redacted is c as it may be printed: the same table says what is a secret. The
// pod template stays, its secrets are references.
func Redacted(c RootConfig) RootConfig {
	for _, d := range descriptions {
		v, ok := lookup(reflect.ValueOf(&c).Elem(), d.key)
		if !ok || v.IsZero() {
			continue
		}
		switch {
		case d.kind == secret && v.Kind() == reflect.String:
			v.SetString(mask)
		case d.kind == address:
			v.SetString(settings.PublicAddress(v.String()))
		case d.kind == names:
			hidden := make(map[string]string, v.Len())
			for _, k := range v.MapKeys() {
				hidden[k.String()] = mask
			}
			v.Set(reflect.ValueOf(hidden))
		}
	}
	return c
}
