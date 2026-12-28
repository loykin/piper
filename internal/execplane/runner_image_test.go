package execplane

import (
	"runtime/debug"
	"testing"
)

func TestRunnerImageIsTheServersOwnVersion(t *testing.T) {
	const sha = "21ae61e58a9e24aaaf1b9096d8c802665bda9ddb"
	build := func(path, version, modified string, deps ...*debug.Module) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: path, Version: version}, Deps: deps, Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: sha}, {Key: "vcs.modified", Value: modified},
		}}
	}
	for name, tc := range map[string]struct {
		info *debug.BuildInfo
		tag  string
	}{
		"release":              {build(piperModule, "v0.0.1", "false"), "v0.0.1"},
		"release candidate":    {build(piperModule, "v0.1.0-rc.1", "false"), "v0.1.0-rc.1"},
		"commit before a tag":  {build(piperModule, "v0.0.0-20261228065039-21ae61e58a9e", "false"), "sha-" + sha},
		"commit after a tag":   {build(piperModule, "v0.0.2-0.20261228065039-21ae61e58a9e", "false"), "sha-" + sha},
		"changed checkout":     {build(piperModule, "v0.0.1+dirty", "true"), "dev"},
		"library of a program": {build("example.com/app", "v9.9.9", "false", &debug.Module{Path: piperModule, Version: "v0.0.1"}), "v0.0.1"},
		"no build information": {nil, "dev"},
	} {
		if got, want := runnerImageOf(tc.info), piperImage+":"+tc.tag; got != want {
			t.Errorf("%s: image = %s, want %s", name, got, want)
		}
	}
}
