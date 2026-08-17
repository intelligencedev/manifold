package runtime

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPublishReachesEverySubscriber(t *testing.T) {
	t.Parallel()

	r := New()
	scope := Scope(1, "song-1")

	a, closeA := r.Subscribe(scope)
	defer closeA()
	b, closeB := r.Subscribe(scope)
	defer closeB()

	r.Publish(scope, Event{Type: EventOpApplied, Version: 2})

	require.Equal(t, int64(2), (<-a).Version)
	require.Equal(t, int64(2), (<-b).Version)
}

func TestScopesAreIsolatedByUser(t *testing.T) {
	t.Parallel()

	r := New()
	mine, closeMine := r.Subscribe(Scope(1, "song-1"))
	defer closeMine()

	// Same project id, different user. Events must not cross.
	r.Publish(Scope(2, "song-1"), Event{Type: EventOpApplied, Version: 9})

	select {
	case ev := <-mine:
		t.Fatalf("received another user's event: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	t.Parallel()

	r := New()
	scope := Scope(1, "song-1")
	ch, unsubscribe := r.Subscribe(scope)

	unsubscribe()
	_, open := <-ch
	require.False(t, open, "unsubscribing must close the channel")

	require.Equal(t, 0, r.SubscriberCount(scope))
	r.Publish(scope, Event{Type: EventOpApplied, Version: 1})
}

func TestUnsubscribeIsIdempotent(t *testing.T) {
	t.Parallel()

	r := New()
	_, unsubscribe := r.Subscribe(Scope(1, "song-1"))
	unsubscribe()
	require.NotPanics(t, unsubscribe, "a handler may unsubscribe in both a defer and an error path")
}

// TestSlowSubscriberIsDisconnected is the important one. Skipping an event for
// a slow client would leave it holding a document that looks current but is
// not, with nothing to ever tell it otherwise. Closing the stream makes the
// client reconnect and refetch, which is recoverable.
func TestSlowSubscriberIsDisconnected(t *testing.T) {
	t.Parallel()

	r := New()
	scope := Scope(1, "song-1")
	ch, unsubscribe := r.Subscribe(scope)
	defer unsubscribe()

	for i := 0; i < subscriberBuffer+5; i++ {
		r.Publish(scope, Event{Type: EventOpApplied, Version: int64(i)})
	}

	// Drain what was buffered; the channel must then be closed rather than
	// simply empty.
	closed := false
	for range subscriberBuffer + 5 {
		if _, open := <-ch; !open {
			closed = true
			break
		}
	}
	require.True(t, closed, "a subscriber that fell behind must be disconnected")
	require.Equal(t, 0, r.SubscriberCount(scope), "the dropped subscriber must be forgotten")
}

func TestPublishStampsTime(t *testing.T) {
	t.Parallel()

	r := New()
	scope := Scope(1, "song-1")
	ch, unsubscribe := r.Subscribe(scope)
	defer unsubscribe()

	r.Publish(scope, Event{Type: EventOpApplied})
	require.False(t, (<-ch).At.IsZero(), "events carry a timestamp for client ordering and diagnostics")
}

func TestNilRuntimeIsUsable(t *testing.T) {
	t.Parallel()

	// Studio may run with the runtime unwired (a store-only deployment, or a
	// test). That must degrade to "no live updates", not panic on every write.
	var r *Runtime
	require.NotPanics(t, func() {
		r.Publish(Scope(1, "x"), Event{})
		ch, done := r.Subscribe(Scope(1, "x"))
		_, open := <-ch
		require.False(t, open)
		done()
		require.Equal(t, 0, r.SubscriberCount(Scope(1, "x")))
	})
}
