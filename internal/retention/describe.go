package retention

import (
	"slices"
	"strconv"
	"strings"

	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/settings"
)

// Describe tells what the last pass did, and that it failed where it did.
func (r *Runner) Describe() ([]settings.Item, settings.Health) {
	last := r.Last()
	health := settings.Health{State: settings.Healthy}
	if len(last) == 0 {
		return []settings.Item{settings.Text("Last Pass", "None since the start; the first is a minute after it")}, health
	}
	var deleted, failed []string
	for _, pass := range last {
		for kind, n := range pass.Deleted {
			if n > 0 {
				deleted = append(deleted, strings.ReplaceAll(kind, "_", " ")+": "+strconv.FormatInt(n, 10))
			}
		}
		if pass.Err != nil {
			failed = append(failed, pass.Job+": "+redact.String(pass.Err.Error()))
		}
	}
	slices.Sort(deleted)
	if len(deleted) == 0 {
		deleted = []string{"Nothing was due"}
		if len(failed) > 0 {
			deleted = []string{"Nothing, because the pass failed"}
		}
	}
	if len(failed) > 0 {
		health = settings.Health{State: settings.Degraded, Message: strings.Join(failed, "; ")}
	}
	return []settings.Item{settings.Time("Last Pass", last[0].At), settings.List("Deleted Then", deleted)}, health
}
