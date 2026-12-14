package fleet

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPublishWhileLeaving(t *testing.T) {
	bus := NewBus(2)
	for range 200 {
		ctx, cancel := context.WithCancel(t.Context())
		_, events := bus.Subscribe(ctx, 1)
		var wg sync.WaitGroup
		wg.Go(func() { bus.Publish(Event{UserID: 1}) })
		cancel()
		for range events {
		}
		wg.Wait()
	}
}

func TestSubscriptionSnapshotAndOverflow(t *testing.T) {
	t.Parallel()
	bus := NewBus(2)
	bus.Publish(Event{RunID: "unrelated", UserID: 2})
	for _, id := range []string{"old", "second", "third"} {
		bus.Publish(Event{RunID: id, UserID: 1})
	}
	snapshot, ch := bus.Subscribe(t.Context(), 1)
	require.Len(t, snapshot, 2)
	require.Equal(t, "second", snapshot[0].RunID)
	require.Equal(t, "third", snapshot[1].RunID)
	require.False(t, snapshot[1].At.IsZero())
	snapshot[1].RunID = "edited"
	require.Equal(t, "third", bus.Recent(1)[1].RunID)
	for range cap(ch) + 1 {
		bus.Publish(Event{RunID: "live", UserID: 1})
	}
	require.Len(t, ch, cap(ch))
	require.Equal(t, "live", (<-ch).RunID)
}

func TestActiveEdges(t *testing.T) {
	t.Parallel()
	events := []Event{{Kind: EventDelegation, ParentCallID: "root", CallID: "done"}, {Kind: EventRunFinished, ParentCallID: "root", CallID: "done"}, {Kind: EventDelegation, ParentCallID: "root", CallID: "busy", Depth: 1}, {Kind: EventRunStarted, At: time.Now()}}
	require.Equal(t, []ActiveEdge{{ParentCallID: "root", CallID: "busy", Depth: 1}}, ActiveEdges(events))
}
