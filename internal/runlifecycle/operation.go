package runlifecycle

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/loykin/piper/internal/pipeline/run"
)

// startOnce is the one rule for the id of a run started on request. The run
// belongs to operationID, the id of the recorded mutation that asked for it
// (projectclient.OperationID): part "" is the only run of the operation and
// takes its id; an operation that starts several runs names each with a part
// that is the same on every attempt (a sweep's trial index, a backfill's
// tick), and the run's id is a UUIDv5 of the two.
//
// When the run exists already it is the answer, and start does not run:
// nothing is validated, created or dispatched again. So a request that is
// run again after its first attempt died continues where that attempt
// stopped. When two attempts run at once, both may get to start; the runs
// primary key lets one create the run and the other answers with it.
//
// Without an operation (a schedule firing, the Go API) every call starts a
// new run under a random id.
func (m *Manager) startOnce(ctx context.Context, projectID, operationID, part string, start func(runID string) error) (string, error) {
	runID := uuid.NewString()
	if operationID != "" {
		runID = operationID
		if part != "" {
			runID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(operationID+"/"+part)).String()
		}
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
