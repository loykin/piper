package serving

import "sync"

// turns lets one command per service run at a time. The zero value is ready.
type turns struct {
	mu    sync.Mutex
	queue map[[2]string]*turn // by project and name
}

type turn struct {
	sync.Mutex
	users int // who has it or waits for it
}

// take waits for the service's turn and returns the function that ends it.
func (t *turns) take(projectID, name string) func() {
	key := [2]string{projectID, name}
	t.mu.Lock()
	if t.queue == nil {
		t.queue = map[[2]string]*turn{}
	}
	own := t.queue[key]
	if own == nil {
		own = &turn{}
		t.queue[key] = own
	}
	own.users++
	t.mu.Unlock()
	own.Lock()
	return func() {
		own.Unlock()
		t.mu.Lock()
		defer t.mu.Unlock()
		if own.users--; own.users == 0 {
			delete(t.queue, key)
		}
	}
}
