package execstore

import (
	"strings"

	"github.com/loykin/piper/internal/integration/outbox"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/store"
)

// Records are the records of the execution plane.
func Records() []store.Records {
	not := func(statuses ...string) string { return "status NOT IN ('" + strings.Join(statuses, "','") + "')" }
	return []store.Records{
		{Table: "notebook_history", At: "stopped_at"},
		{Table: "service_history", At: "stopped_at"},
		{Table: "run_requests", At: "updated_at", Where: not(runrequest.StatusAwaitingApproval, runrequest.StatusStarting)},
		{Table: "notebook_executions", At: "updated_at", Where: not(append([]string{execution.StatusAwaitingApproval}, execution.ActiveExecutionStatuses...)...)},
		// The next event of a run takes its number from the last one, so that one
		// stays as long as the run.
		{Table: "integration_outbox_events", At: "COALESCE(delivered_at, created_at)", Where: "status IN ('" + string(outbox.StatusDelivered) + "','" + string(outbox.StatusDisabled) + `')
			AND (NOT EXISTS (SELECT 1 FROM runs WHERE runs.project_id=integration_outbox_events.project_id AND runs.id=integration_outbox_events.aggregate_id)
				OR EXISTS (SELECT 1 FROM integration_outbox_events later WHERE later.integration_id=integration_outbox_events.integration_id
					AND later.aggregate_type=integration_outbox_events.aggregate_type AND later.aggregate_id=integration_outbox_events.aggregate_id
					AND later.sequence > integration_outbox_events.sequence))`},
	}
}
