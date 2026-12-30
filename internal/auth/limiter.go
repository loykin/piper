package auth

import (
	"sync"
	"time"
)

const (
	freeAttempts    = 5
	maxAttemptWait  = time.Minute
	attemptMemory   = 15 * time.Minute
	maxAttemptsKept = 10_000
)

// attemptLimiter slows down repeated password attempts. A key has
// freeAttempts tries; from then on it waits after each one, 1 s and twice as
// long every time up to maxAttemptWait. It never locks a key for good, so
// nobody can shut the owner of an account out of it. A key without an
// attempt for attemptMemory starts over. It lives in memory: the control
// plane is one process, and a restart costs an attacker more than it gives.
type attemptLimiter struct {
	now func() time.Time

	mu   sync.Mutex
	keys map[string]*attempts
}

type attempts struct {
	count int
	last  time.Time
	next  time.Time
}

func newAttemptLimiter() *attemptLimiter {
	return &attemptLimiter{now: time.Now, keys: map[string]*attempts{}}
}

// take counts one attempt for key, before its outcome is known, so attempts
// sent at the same time are all counted. It returns how long to wait when
// the attempt is refused, else 0.
func (l *attemptLimiter) take(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	a := l.keys[key]
	if a != nil && now.Sub(a.last) > attemptMemory {
		a = nil
	}
	if a == nil {
		l.makeRoom(now)
		a = &attempts{}
		l.keys[key] = a
	}
	if wait := a.next.Sub(now); wait > 0 {
		return wait
	}
	a.count++
	a.last = now
	if over := a.count - freeAttempts; over >= 0 {
		wait := maxAttemptWait
		if over < 6 {
			wait = time.Second << over
		}
		a.next = now.Add(wait)
	}
	return 0
}

// forget ends the count of key: the attempt succeeded.
func (l *attemptLimiter) forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys, key)
}

// makeRoom keeps the map bounded: the keys past their memory go first, and
// all of them when that is not enough.
func (l *attemptLimiter) makeRoom(now time.Time) {
	if len(l.keys) < maxAttemptsKept {
		return
	}
	for key, a := range l.keys {
		if now.Sub(a.last) > attemptMemory {
			delete(l.keys, key)
		}
	}
	if len(l.keys) >= maxAttemptsKept {
		clear(l.keys)
	}
}
