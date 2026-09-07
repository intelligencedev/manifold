// Package runtime fans out Studio document changes to connected clients.
//
// It is deliberately in-process and unpersisted: it carries live notifications,
// not history. The authority for a song is the stored document and its version,
// so a client that misses an event recovers by refetching rather than by asking
// this package to replay anything.
package runtime

import (
	"fmt"
	"sync"
	"time"

	"manifold/internal/studio/ops"
)

// EventType names a notification.
type EventType string

const (
	// EventSnapshot is sent once when a subscriber attaches, so it learns the
	// current version without a separate request and can tell immediately
	// whether the document it holds is current.
	EventSnapshot EventType = "snapshot"
	// EventOpApplied reports an applied operation batch.
	EventOpApplied EventType = "op_applied"
)

// Event is one notification.
type Event struct {
	Type    EventType `json:"type"`
	Version int64     `json:"version"`
	Ops     []ops.Op  `json:"ops,omitempty"`
	// Origin echoes the client-supplied token from the write that caused this,
	// so a client can recognise its own edit arriving back and skip re-applying
	// what it already applied optimistically.
	Origin string    `json:"origin,omitempty"`
	At     time.Time `json:"at"`
}

// subscriberBuffer is how many events a slow client may fall behind before it
// is disconnected. It is small on purpose: see Publish.
const subscriberBuffer = 32

type subscriber struct {
	ch chan Event
	// closed guards against closing twice when a slow subscriber is dropped
	// concurrently with an explicit unsubscribe.
	closed bool
}

// Runtime holds the live subscribers for each song.
type Runtime struct {
	mu   sync.Mutex
	subs map[string]map[*subscriber]struct{}
}

// New returns an empty runtime.
func New() *Runtime {
	return &Runtime{subs: map[string]map[*subscriber]struct{}{}}
}

// Scope keys a song's subscriber set. The user id is part of the key so one
// user's events can never reach another's stream, even if project ids were ever
// to collide across users.
func Scope(userID int64, projectID string) string {
	return fmt.Sprintf("%d/%s", userID, projectID)
}

// Subscribe attaches to a song's event stream. The returned function detaches
// and must be called; the channel is closed on detach or when the subscriber
// falls too far behind.
func (r *Runtime) Subscribe(scope string) (<-chan Event, func()) {
	if r == nil {
		ch := make(chan Event)
		close(ch)
		return ch, func() {}
	}

	sub := &subscriber{ch: make(chan Event, subscriberBuffer)}

	r.mu.Lock()
	if r.subs[scope] == nil {
		r.subs[scope] = map[*subscriber]struct{}{}
	}
	r.subs[scope][sub] = struct{}{}
	r.mu.Unlock()

	var once sync.Once
	return sub.ch, func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.removeLocked(scope, sub)
		})
	}
}

// Publish delivers an event to every subscriber of a song.
//
// A subscriber whose buffer is full is disconnected rather than skipped.
// Dropping one event silently would leave that client holding a document that
// looks current but is not, and nothing would ever tell it otherwise; closing
// the stream makes the client reconnect and refetch, which is recoverable.
func (r *Runtime) Publish(scope string, event Event) {
	if r == nil {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for sub := range r.subs[scope] {
		if sub.closed {
			continue
		}
		select {
		case sub.ch <- event:
		default:
			r.removeLocked(scope, sub)
		}
	}
}

func (r *Runtime) removeLocked(scope string, sub *subscriber) {
	if _, ok := r.subs[scope][sub]; !ok {
		return
	}
	delete(r.subs[scope], sub)
	if len(r.subs[scope]) == 0 {
		delete(r.subs, scope)
	}
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
}

// SubscriberCount reports how many clients are attached to a song. It exists
// for tests and diagnostics.
func (r *Runtime) SubscriberCount(scope string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.subs[scope])
}
