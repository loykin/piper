// Package reported remembers the status last reported for each workload, so
// the notebook and serving k8s drivers' Observe loops report only changes.
package reported

import "sync"

// Tracker holds the last reported status per workload key, guarded by its
// own mutex. The zero value is not usable — construct with New.
type Tracker struct {
	mu         sync.Mutex
	lastStatus map[string]string
}

// New returns an empty Tracker.
func New() *Tracker { return &Tracker{lastStatus: map[string]string{}} }

// Forget drops the last status recorded for key, so the next StatusChanged
// call for it reports again.
func (t *Tracker) Forget(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.lastStatus, key)
}

// StatusChanged reports whether status differs from the last status recorded
// for key, and records status as the new last-known value either way. A key
// with no prior recorded status has an implicit last status of "" — so the
// first call for a key returns true for any non-empty status (matching both
// original driver implementations, which only ever call this after already
// excluding status == "").
func (t *Tracker) StatusChanged(key, status string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lastStatus[key] == status {
		return false
	}
	t.lastStatus[key] = status
	return true
}
