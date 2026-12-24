package memory

import (
	"context"
	"slices"
	"sync"
	"time"
	"weak"
)

// Sessions share the store lifetime even after eviction from the app's cache.
// Stop inference first, then flush accepted writes before closing SQLite.
type evolvingWorkers struct {
	mu        sync.Mutex
	ctx       context.Context
	stop      context.CancelFunc
	producers sync.WaitGroup
	writes    sync.WaitGroup
	drained   bool
	// writes to the store are serialized across sessions, so a delete cannot
	// be undone by another session's write that is already under way.
	writeMu  sync.Mutex
	sessions []weak.Pointer[EvolvingMemory]
}

// register tracks a session cache without keeping it alive after eviction.
func (w *evolvingWorkers) register(em *EvolvingMemory) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sessions = slices.DeleteFunc(w.sessions, func(p weak.Pointer[EvolvingMemory]) bool { return p.Value() == nil })
	w.sessions = append(w.sessions, weak.Make(em))
}

// userSessions returns the live caches that belong to one user.
func (w *evolvingWorkers) userSessions(userID int64) []*EvolvingMemory {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []*EvolvingMemory
	for _, p := range w.sessions {
		if em := p.Value(); em != nil && em.userID == userID {
			out = append(out, em)
		}
	}
	return out
}

// NewSession creates an isolated entry cache backed by the same store and workers.
func (em *EvolvingMemory) NewSession(userID int64, sessionID string) *EvolvingMemory {
	cfg := *em.config
	cfg.UserID = userID
	cfg.SessionID = sessionID
	cfg.JanitorInterval = -1
	return newEvolvingMemory(cfg, em.workers)
}

// Busy reports whether eviction would hide an uncommitted episode.
func (em *EvolvingMemory) Busy() bool { return em.pending.Load() > 0 }

// StartEpisode schedules a detached episode and returns false during shutdown.
func (em *EvolvingMemory) StartEpisode(ctx context.Context, fn func(context.Context)) bool {
	w := em.workers
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx.Err() != nil {
		return false
	}
	em.pending.Add(1)
	w.producers.Go(func() {
		defer em.pending.Add(-1)
		call, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(w.ctx, cancel)
		defer stop()
		fn(call)
	})
	return true
}

// Close stops background work across the store and all sessions. The root
// memory owner calls it before closing the database.
func (em *EvolvingMemory) Close() {
	w := em.workers
	w.mu.Lock()
	w.stop()
	w.mu.Unlock()
	w.producers.Wait()
	w.mu.Lock()
	w.drained = true
	w.mu.Unlock()
	w.writes.Wait()
}

func (em *EvolvingMemory) writeAsync(delay time.Duration, fn func()) {
	w := em.workers
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.drained {
		return
	}
	em.pending.Add(1)
	w.writes.Go(func() {
		defer em.pending.Add(-1)
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-w.ctx.Done():
			}
		}
		// Check the snapshot version after taking the lock. An older write
		// cannot finish after a newer snapshot has committed.
		w.writeMu.Lock()
		defer w.writeMu.Unlock()
		fn()
	})
}
