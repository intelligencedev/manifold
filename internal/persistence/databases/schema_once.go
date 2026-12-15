package databases

import "sync"

// schemaOnce runs a store's schema setup until one attempt succeeds. A failed
// or canceled attempt is not remembered, so the next caller tries again
// instead of receiving the first caller's error for the life of the process.
type schemaOnce struct {
	mu   sync.Mutex
	done bool
}

// Do runs fn unless an earlier call already succeeded. Concurrent callers wait
// for the attempt in progress.
func (o *schemaOnce) Do(fn func() error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return nil
	}
	if err := fn(); err != nil {
		return err
	}
	o.done = true
	return nil
}
