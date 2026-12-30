package auth

import (
	"testing"
	"time"
)

func TestAttemptLimiterWaitsGrowAndEnd(t *testing.T) {
	now := time.Now()
	l := newAttemptLimiter()
	l.now = func() time.Time { return now }
	for range freeAttempts {
		if wait := l.take("a"); wait != 0 {
			t.Fatalf("a free attempt waits %v", wait)
		}
	}
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		want *= time.Second
		if wait := l.take("a"); wait != want {
			t.Fatalf("wait = %v, want %v", wait, want)
		}
		now = now.Add(want)
		if wait := l.take("a"); wait != 0 {
			t.Fatalf("after waiting %v: still %v", want, wait)
		}
	}
	if wait := l.take("b"); wait != 0 {
		t.Fatalf("another key waits %v", wait)
	}
	l.forget("a")
	if wait := l.take("a"); wait != 0 {
		t.Fatalf("after a success: %v", wait)
	}
	for range freeAttempts {
		l.take("c")
	}
	now = now.Add(attemptMemory + time.Second)
	if wait := l.take("c"); wait != 0 || l.keys["c"].count != 1 {
		t.Fatalf("after %v: wait %v, count %d", attemptMemory, wait, l.keys["c"].count)
	}
}

func TestAttemptLimiterStaysBounded(t *testing.T) {
	l := newAttemptLimiter()
	for i := range maxAttemptsKept + 10 {
		l.take(time.Duration(i).String())
	}
	if len(l.keys) > maxAttemptsKept {
		t.Fatalf("%d keys kept", len(l.keys))
	}
}
