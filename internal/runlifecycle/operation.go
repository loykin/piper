package runlifecycle

import (
	"context"
	"errors"

	"github.com/loykin/piper/internal/nameid"
	"github.com/loykin/piper/internal/pipeline/run"
)

// startOnce is the one rule for the id of a run started on request. The run
// belongs to operationID, the id of the recorded mutation that asked for it
// (projectclient.OperationID), and its id is made of the pipeline's name and
// that id (nameid.Of). An operation that starts several runs adds a part that
// is the same on every attempt: a sweep's trial index, a backfill's tick.
//
// When the run exists already it is the answer, and start does not run:
// nothing is validated, created or dispatched again. So a request that is
// run again after its first attempt died continues where that attempt
// stopped. When two attempts run at once, both may get to start; the runs
// primary key lets one create the run and the other answers with it.
//
// Without an operation (a schedule firing, the Go API) every call starts a
// new run under a random id.
func (m *Manager) startOnce(ctx context.Context, projectID, pipelineName, operationID, part string, start func(runID string) error) (string, error) {
	unique := operationID
	if unique == "" {
		unique = nameid.New()
	}
	if part != "" {
		unique += "-" + part
	}
	runID := nameid.Of(pipelineName, unique)
	if operationID != "" {
		existing, err := m.deps.RunRepo.Get(ctx, projectID, runID)
		if err != nil {
			return "", err
		}
		if existing != nil {
			return runID, nil
		}
	}
	if err := start(runID); err != nil && !errors.Is(err, run.ErrIDTaken) {
		return "", err
	}
	return runID, nil
}
