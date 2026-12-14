package agentd

import (
	"context"
	"sync"

	"manifold/internal/codeqa"
)

type codeQARuntime struct {
	mu          sync.RWMutex
	ctx         context.Context
	cancel      context.CancelFunc
	runs        sync.WaitGroup
	subscribers map[int64]map[string]map[chan struct{}]struct{}
}

func newCodeQARuntime() *codeQARuntime {
	ctx, cancel := context.WithCancel(context.Background())
	return &codeQARuntime{ctx: ctx, cancel: cancel, subscribers: make(map[int64]map[string]map[chan struct{}]struct{})}
}

func (r *codeQARuntime) subscribeRun(userID int64, runID string) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.subscribers[userID]; !ok {
		r.subscribers[userID] = make(map[string]map[chan struct{}]struct{})
	}
	if _, ok := r.subscribers[userID][runID]; !ok {
		r.subscribers[userID][runID] = make(map[chan struct{}]struct{})
	}
	ch := make(chan struct{}, 1)
	r.subscribers[userID][runID][ch] = struct{}{}
	return ch
}

func (r *codeQARuntime) unsubscribeRun(userID int64, runID string, ch chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	userSubs := r.subscribers[userID]
	if userSubs == nil {
		return
	}
	runSubs := userSubs[runID]
	if runSubs == nil {
		return
	}
	delete(runSubs, ch)
	if len(runSubs) == 0 {
		delete(userSubs, runID)
	}
	if len(userSubs) == 0 {
		delete(r.subscribers, userID)
	}
}

// Events are durable. A single pending notification covers every event
// appended while the view is busy and never loses the final state.
func (r *codeQARuntime) publish(userID int64, event codeqa.RunEvent) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for ch := range r.subscribers[userID][event.RunID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (r *codeQARuntime) start(fn func(context.Context)) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil {
		return false
	}
	r.runs.Go(func() { fn(r.ctx) })
	return true
}

func (r *codeQARuntime) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cancel()
	r.mu.Unlock()
	r.runs.Wait()
}
