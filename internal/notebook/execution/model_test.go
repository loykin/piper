package execution

import "testing"

func TestActiveExecutionStatusesMatchesTerminalComplement(t *testing.T) {
	// Every status is either terminal or in ActiveExecutionStatuses (plus
	// awaiting_approval, which is neither — it hasn't entered the
	// queued/running/cancelling lifecycle recovery scans, so it is
	// deliberately excluded from both).
	active := map[string]bool{}
	for _, s := range ActiveExecutionStatuses {
		active[s] = true
	}
	all := []string{StatusAwaitingApproval, StatusQueued, StatusRunning, StatusCancelling, StatusSucceeded, StatusConflicted, StatusFailed, StatusTimedOut, StatusCancelled}
	for _, s := range all {
		terminal := executionEnded(s)
		isActive := active[s]
		if terminal && isActive {
			t.Errorf("%q is both terminal and in ActiveExecutionStatuses", s)
		}
		if !terminal && !isActive && s != StatusAwaitingApproval {
			t.Errorf("%q is neither terminal nor in ActiveExecutionStatuses", s)
		}
	}
}
