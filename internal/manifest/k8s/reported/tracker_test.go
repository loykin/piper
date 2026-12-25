package reported

import "testing"

func TestTracker_StatusChanged(t *testing.T) {
	tr := New()

	if !tr.StatusChanged("a", "starting") {
		t.Fatalf("first call for a key should report changed")
	}
	if tr.StatusChanged("a", "starting") {
		t.Fatalf("repeating the same status should report unchanged")
	}
	if !tr.StatusChanged("a", "running") {
		t.Fatalf("a genuine status change should report changed")
	}
	if tr.StatusChanged("a", "running") {
		t.Fatalf("repeating the new status should report unchanged")
	}

	// Independent keys are tracked separately.
	if !tr.StatusChanged("b", "starting") {
		t.Fatalf("first call for a different key should report changed regardless of other keys' state")
	}
}
