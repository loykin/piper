package execplane

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/schedule"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/template"
	"github.com/loykin/piper/internal/tensorboard"
)

// TestListRowsLeaveTheYAMLToTheDetail keeps a page of a list small.
func TestListRowsLeaveTheYAMLToTheDetail(t *testing.T) {
	const yaml = "kind: only-in-the-detail"
	for name, rows := range map[string]any{
		"runs":         run.NewRunResponses([]*run.Run{{PipelineYAML: yaml}}),
		"schedules":    schedule.NewScheduleResponses([]*schedule.Schedule{{PipelineYAML: yaml}}),
		"templates":    template.NewTemplateResponses([]*template.Template{{YAML: yaml}}),
		"services":     serving.NewServiceResponses([]*serving.Service{{YAML: yaml}}),
		"notebooks":    notebook.NewNotebookServerResponses([]*notebook.NotebookServer{{YAML: yaml}}),
		"tensorboards": tensorboard.NewResponses([]*tensorboard.TensorBoard{{YAML: yaml}}),
	} {
		body, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), yaml) {
			t.Errorf("%s: a row has the YAML: %s", name, body)
		}
	}
}
