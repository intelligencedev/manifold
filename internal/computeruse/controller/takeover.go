package controller

import (
	"context"
	"sync"
	"time"

	cu "manifold/internal/computeruse"
)

// raiseTimeout bounds the wait for an app that Manifold brought to the front.
const raiseTimeout = 500 * time.Millisecond

// takeover notices that the user works in the app a task controls. Input counts
// only from the moment the app is bound. Before that, the user is starting the
// task and Manifold is opening the app or bringing it forward, and nothing was
// sent to it yet.
type takeover struct {
	front  func() int
	counts func() cu.InputCounts

	mu    sync.Mutex
	pid   int
	base  cu.InputCounts
	early string // The kinds of input that arrived before the app was bound.
	fired string // The kinds of input that stopped the task.
}

func newTakeover(front func() int, counts func() cu.InputCounts) *takeover {
	return &takeover{front: front, counts: counts, base: counts()}
}

// bind starts watching pid. If Manifold raised the app, it first waits for that
// to finish, so that the switch itself is not taken for the user.
func (w *takeover) bind(ctx context.Context, pid int, raised bool) {
	for start := time.Now(); raised && w.front() != pid && time.Since(start) < raiseTimeout; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
	now := w.counts()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pid, w.early, w.base = pid, now.Since(w.base), now
}

// check fails once input arrived while the app is in front. An app that only
// brought itself forward does not stop the task.
func (w *takeover) check() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pid <= 0 || w.front() != w.pid {
		return nil
	}
	if kinds := w.counts().Since(w.base); kinds != "" {
		w.fired = kinds
		return cu.ErrTakeover
	}
	return nil
}

// note is what the journal keeps, such as "binding:click takeover:key".
func (w *takeover) note() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var note string
	if w.early != "" {
		note = "binding:" + w.early
	}
	if w.fired != "" {
		if note != "" {
			note += " "
		}
		note += "takeover:" + w.fired
	}
	return note
}
