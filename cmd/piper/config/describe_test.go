package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// leaves is every key the file can have, with the pod template.
func leaves(t reflect.Type, prefix string) []string {
	var out []string
	for i := range t.NumField() {
		f := t.Field(i)
		key := prefix + strings.Split(f.Tag.Get("yaml"), ",")[0]
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			out = append(out, leaves(ft, key+".")...)
			continue
		}
		out = append(out, key)
	}
	return out
}

// A key nobody described would be missing on System > Settings, and one that
// is a secret would be printed by `config show`.
func TestEveryKeyIsDescribed(t *testing.T) {
	seen := map[string]int{}
	for _, d := range descriptions {
		seen[d.key]++
		if d.label == "" || d.section == "" && d.kind != unlisted {
			t.Errorf("%s has no label or section", d.key)
		}
		if isUnder(d.key, ExecutionPlaneKeys) && isUnder(d.key, ControlPlaneKeys) {
			t.Errorf("%s belongs to both planes", d.key)
		}
	}
	for _, key := range leaves(reflect.TypeFor[RootConfig](), "") {
		if seen[key] != 1 {
			t.Errorf("%s is described %d times in describe.go, want once", key, seen[key])
		}
		delete(seen, key)
	}
	for key := range seen {
		t.Errorf("%s is described and no key", key)
	}
}

// marked is a config whose every text holds MARK, in a query and a password
// where it is an address.
func marked(mode, runtime string) RootConfig {
	var c RootConfig
	var fill func(v reflect.Value)
	fill = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Struct:
			for i := range v.NumField() {
				fill(v.Field(i))
			}
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.String:
			v.SetString("MARK")
		}
	}
	fill(reflect.ValueOf(&c).Elem())
	c.Home.Members = map[string]string{"member-1": "MARK"}
	c.Runtime.PodTemplate = map[string]any{"spec": map[string]any{"x": "MARK"}}
	for _, u := range []*string{&c.Storage.URL, &c.Stats.Metrics.URL, &c.Home.URL, &c.Runtime.WorkloadURL} {
		*u = "https://u:MARK@host/path?token=MARK"
	}
	c.Deployment.Mode, c.Runtime.Type = mode, runtime
	return c
}

func TestNoSecretIsShown(t *testing.T) {
	secrets := map[string]bool{}
	for _, d := range descriptions {
		if d.kind == secret || d.kind == address || d.kind == names {
			secrets[d.key] = true
		}
	}
	// By name, so that a new secret taken for a text is found.
	for _, d := range descriptions {
		for _, word := range []string{"token", "secret", "dsn", "password", "_key", "url"} {
			if strings.Contains(d.key, word) && !secrets[d.key] && d.key != "server.allow_insecure_dev_key" && d.key != "server.tls.key_file" && d.key != "server.schedule.misfire_policy" {
				t.Errorf("%s sounds like a secret and is shown", d.key)
			}
		}
	}
	for _, mode := range []string{"", DeploymentModeMember} {
		for _, runtime := range []string{"", RuntimeK8s, RuntimeDocker, RuntimeBaremetal} {
			control, execution := Describe(marked(mode, runtime), nil)
			for _, sheet := range []any{control, execution} {
				raw, _ := json.Marshal(sheet)
				var out struct {
					Sections []struct{ Items []struct{ Key, Value string } }
				}
				if err := json.Unmarshal(raw, &out); err != nil {
					t.Fatal(err)
				}
				for _, section := range out.Sections {
					for _, item := range section.Items {
						if secrets[item.Key] && strings.Contains(item.Value, "MARK") {
							t.Errorf("%s = %s", item.Key, item.Value)
						}
					}
				}
			}
		}
	}
	c := marked("", RuntimeK8s)
	shown := Redacted(c)
	raw, err := yaml.Marshal(shown)
	if err != nil {
		t.Fatal(err)
	}
	for key := range secrets {
		v, ok := lookup(reflect.ValueOf(shown), key)
		if ok && key != "runtime.pod_template" && strings.Contains(fmt.Sprint(v), "MARK") {
			t.Errorf("config show prints %s", key)
		}
	}
	if !strings.Contains(string(raw), mask) || c.Home.Members["member-1"] != "MARK" || c.Storage.Token != "MARK" {
		t.Error("the config itself was changed, or nothing was masked")
	}
}

func values(t *testing.T, sheet any) map[string]string {
	t.Helper()
	raw, _ := json.Marshal(sheet)
	var out struct {
		Sections []struct {
			Title string
			Items []struct {
				Key, Value string
				Default    bool
			}
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, section := range out.Sections {
		for _, item := range section.Items {
			if _, twice := all[item.Key]; twice {
				t.Errorf("%s is told twice", item.Key)
			}
			all[item.Key] = item.Value
			if item.Default {
				all[item.Key] += " (default)"
			}
		}
	}
	return all
}

func TestDescribeTellsEachPlaneItsOwn(t *testing.T) {
	c := Defaults()
	c.Runtime.Type = RuntimeBaremetal
	c.Server.Retention.RunTTL = 48 * time.Hour
	c.Server.WorkloadKey = "made"
	sources := map[string]string{"server.retention.run_ttl": "config", "runtime.type": "environment"}
	control, execution := Describe(c, sources)
	home, member := values(t, control), values(t, execution)
	for key, want := range map[string]string{
		"server.retention.run_ttl":      "2 days",
		"server.retention.artifact_ttl": "Never (default)",
		"server.retention.record_ttl":   "90 days (default)",
		"runtime.type":                  "baremetal",
		"storage.url":                   "Built in (default)",
		"server.workload_key":           "Made by Piper (default)",
		"stats.spool.max_bytes":         "1 GiB (default)",
		"notebook_execution.mcp_policy": "approval_required (default)",
	} {
		if member[key] != want {
			t.Errorf("%s = %q, want %q", key, member[key], want)
		}
		if _, there := home[key]; there {
			t.Errorf("the Home tells %s", key)
		}
	}
	if home["server.retention.audit_ttl"] != "365 days (default)" || home["server.http_addr"] != ":8080 (default)" || home["server.data_dir"] == "" {
		t.Errorf("home = %v", home)
	}
	for _, key := range []string{"runtime.namespaces", "runtime.docker.network", "server.data_dir", "home.url", "server.retention.audit_ttl"} {
		if v, there := member[key]; there {
			t.Errorf("a bare metal Local Member tells %s = %s", key, v)
		}
	}

	c.Deployment.Mode = DeploymentModeMember
	control, execution = Describe(c, sources)
	member = values(t, execution)
	if len(control.Sections) != 0 || member["server.data_dir"] == "" || member["home.url"] == "" || member["server.retention.audit_ttl"] != "" {
		t.Errorf("a Member: %v; control %v", member, control)
	}

	c = Defaults() // a Home without a Local Member
	if _, execution = Describe(c, nil); len(execution.Sections) != 0 {
		t.Errorf("no execution plane, and it tells %+v", execution)
	}
}

// When data goes is worth seeing also where nobody set it; a log level is not.
func TestDescribeMarksWhatIsWorthSeeing(t *testing.T) {
	c := Defaults()
	c.Runtime.Type = "baremetal"
	control, execution := Describe(c, nil)
	always := map[string]bool{}
	for _, section := range append(control.Sections, execution.Sections...) {
		for _, item := range section.Items {
			always[item.Key] = item.Always
		}
	}
	for key, want := range map[string]bool{
		"runtime.type": true, "server.retention.run_ttl": true, "server.retention.audit_ttl": true, "log.level": false, "storage.token": false,
	} {
		if got, told := always[key]; !told || got != want {
			t.Errorf("%s: always = %v (told: %v), want %v", key, got, told, want)
		}
	}
}
