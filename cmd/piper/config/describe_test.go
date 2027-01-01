package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/settings"
)

// fill sets every text of v to MARK and calls leaf with its key.
func fill(v reflect.Value, key string, leaf func(key string, v reflect.Value)) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i), strings.TrimPrefix(key+"."+strings.Split(v.Type().Field(i).Tag.Get("yaml"), ",")[0], "."), leaf)
		}
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		fill(v.Elem(), key, leaf)
	default:
		leaf(key, v)
	}
}

// By name, so that a new secret that nobody hides is found.
func TestNoSecretIsShown(t *testing.T) {
	var c RootConfig
	secretKey := func(key string) bool {
		return !slices.Contains([]string{"server.tls.key_file"}, key) &&
			slices.ContainsFunc([]string{"token", "secret", "dsn", "password", "_key", "url", "home.members"}, func(word string) bool { return strings.Contains(key, word) })
	}
	fill(reflect.ValueOf(&c).Elem(), "", func(key string, v reflect.Value) {
		switch {
		case v.Kind() == reflect.String && strings.Contains(key, "url"):
			v.SetString("https://u:MARK@host/path?token=MARK")
		case v.Kind() == reflect.String && secretKey(key):
			v.SetString("MARK")
		}
	})
	c.Home.Members = map[string]string{"member-1": "MARK"}
	shown := Redacted(c)
	fill(reflect.ValueOf(&shown).Elem(), "", func(key string, v reflect.Value) {
		if secretKey(key) && strings.Contains(fmt.Sprint(v), "MARK") {
			t.Errorf("config show prints %s", key)
		}
	})
	if shown.Storage.Token != mask || c.Home.Members["member-1"] != "MARK" || c.Storage.Token != "MARK" {
		t.Error("the config itself was changed, or nothing was masked")
	}
	for _, mode := range []string{"", DeploymentModeMember} {
		for _, runtime := range []string{"", RuntimeK8s, RuntimeDocker, RuntimeBaremetal} {
			c.Deployment.Mode, c.Runtime.Type = mode, runtime
			control, execution := Describe(c)
			if raw, _ := json.Marshal([]any{control, execution}); strings.Contains(string(raw), "MARK") {
				t.Errorf("%q, %q: %s", mode, runtime, raw)
			}
		}
	}
}

func TestDescribeTellsEachPlaneItsOwn(t *testing.T) {
	values := func(sheet settings.Sheet) map[string]string {
		all := map[string]string{}
		for _, section := range sheet.Sections {
			for _, item := range section.Items {
				all[item.Label] = string(item.Value)
			}
		}
		return all
	}
	c := Defaults()
	c.Runtime.Type = RuntimeBaremetal
	c.Server.Retention.RunTTL = 48 * time.Hour
	control, execution := Describe(c)
	home, member := values(control), values(execution)
	for label, want := range map[string]string{
		"All of a Run Deleted After": "2 days", "Files of a Run Deleted After": "Never", "Records Deleted After": "90 days", "Kind": "baremetal",
	} {
		if member[label] != want || home[label] != "" {
			t.Errorf("%s = %q on the Member, %q on the Home; want %q there only", label, member[label], home[label], want)
		}
	}
	if home["Sign-Ins and Federation Events Deleted After"] != "365 days" || home["Data Folder"] == "" || member["Data Folder"] != "" {
		t.Errorf("home = %v, member = %v", home, member)
	}

	c.Stats.Metrics.ManageRetention, c.Server.HTTPAddr = false, ""
	control, execution = Describe(c)
	if _, shown := values(execution)["Metrics Deleted After"]; shown || values(control)["Listens On"] != DefaultHTTPAddr {
		t.Errorf("a deletion that Piper does not do, or no default address: %v, %v", values(execution), values(control))
	}

	c.Deployment.Mode, c.Home.URL = DeploymentModeMember, "https://home"
	control, execution = Describe(c)
	if member = values(execution); len(control.Sections) != 0 || member["Data Folder"] == "" || member["Home"] != "https://home" {
		t.Errorf("a Member: %v; control %v", member, control)
	}
	if _, execution = Describe(Defaults()); len(execution.Sections) != 0 {
		t.Errorf("no execution plane, and it tells %+v", execution)
	}
}
