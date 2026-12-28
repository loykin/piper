package execplane

import (
	"regexp"
	"runtime/debug"
)

const (
	piperModule = "github.com/loykin/piper"
	piperImage  = "ghcr.io/loykin/piper"
)

var (
	releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	// commitVersion ends the version Go gives a commit that has no tag.
	commitVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)
)

// defaultPipelineRunnerImage is the image whose piper binary k8s Jobs and the
// serving artifact fetcher run: the one published for the build this server
// is, so that both ends of the protocol between them are the same version. The
// publish jobs of ci.yml and release.yml in .github/workflows give the tags.
func defaultPipelineRunnerImage() string {
	info, _ := debug.ReadBuildInfo()
	return runnerImageOf(info)
}

func runnerImageOf(info *debug.BuildInfo) string {
	if info != nil {
		version := info.Main.Version
		if info.Main.Path != piperModule { // embedded as a library
			for _, dep := range info.Deps {
				if dep.Path == piperModule {
					version = dep.Version
				}
			}
		}
		if releaseVersion.MatchString(version) && !commitVersion.MatchString(version) {
			return piperImage + ":" + version
		}
		if info.Main.Path == piperModule {
			vcs := map[string]string{}
			for _, s := range info.Settings {
				vcs[s.Key] = s.Value
			}
			if vcs["vcs.revision"] != "" && vcs["vcs.modified"] == "false" {
				return piperImage + ":sha-" + vcs["vcs.revision"]
			}
		}
	}
	return piperImage + ":dev" // a changed checkout, which has no image of its own
}
