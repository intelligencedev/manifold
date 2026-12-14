package belief_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/persistence/databases"
)

type changeRecorder struct {
	mu      sync.Mutex
	events  []belief.ChangeEvent
	entered chan struct{}
	release chan struct{}
}

func (r *changeRecorder) OnBeliefChanged(_ context.Context, ev belief.ChangeEvent) {
	if r.entered != nil {
		r.entered <- struct{}{}
		<-r.release
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *changeRecorder) kinds() []belief.ChangeKind {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []belief.ChangeKind
	for _, ev := range r.events {
		out = append(out, ev.Kind)
	}
	return out
}

type closableStore struct {
	belief.Store
	closed bool
	err    error
}

func (s *closableStore) Close() { s.closed = true }

func (s *closableStore) UpsertBelief(ctx context.Context, item belief.Belief) (belief.Belief, error) {
	if s.err != nil {
		return belief.Belief{}, s.err
	}
	return s.Store.UpsertBelief(ctx, item)
}

func seedBelief(t *testing.T, store belief.Store) belief.Belief {
	t.Helper()
	item, err := store.UpsertBelief(t.Context(), belief.Belief{
		TenantID: 7, ScopeID: "scope", Statement: "The queue is durable.",
		Status: belief.BeliefStatusActive, Confidence: 0.9,
	})
	require.NoError(t, err)
	return item
}

func TestNotifyingStoreReportsOnlyRealChanges(t *testing.T) {
	t.Parallel()
	store := belief.NewNotifyingStore(databases.NewMemoryBeliefStore(), 8)
	seen := &changeRecorder{}
	store.RegisterListener(seen)
	store.RegisterListener(nil)

	item := seedBelief(t, store)
	item, err := store.UpsertBelief(t.Context(), item)
	require.NoError(t, err)
	store.Close()
	require.Empty(t, seen.kinds(), "creating or repeating a belief is not a change")

	store = belief.NewNotifyingStore(store.Store, 8)
	store.RegisterListener(seen)
	past := time.Now().Add(-time.Hour)
	item.Status, item.Confidence, item.ExpiresAt = belief.BeliefStatusRetracted, 0.2, &past
	_, err = store.UpsertBelief(t.Context(), item)
	require.NoError(t, err)
	store.Close()
	require.Equal(t, []belief.ChangeKind{belief.ChangeStatus, belief.ChangeConfidence, belief.ChangeExpiry}, seen.kinds())
	require.Equal(t, int64(7), seen.events[0].TenantID)
	require.Equal(t, item.ID, seen.events[0].BeliefID)
	require.InDelta(t, 0.9, seen.events[0].Before.Confidence, 1e-9)
	require.Zero(t, store.DroppedEvents())
}

func TestNotifyingStoreCloseDeliversQueuedChanges(t *testing.T) {
	t.Parallel()
	inner := &closableStore{Store: databases.NewMemoryBeliefStore()}
	store := belief.NewNotifyingStore(inner, 8)
	seen := &changeRecorder{entered: make(chan struct{}, 8), release: make(chan struct{})}
	store.RegisterListener(seen)
	item := seedBelief(t, store)
	for _, confidence := range []float64{0.6, 0.4, 0.2} {
		item.Confidence = confidence
		_, err := store.UpsertBelief(t.Context(), item)
		require.NoError(t, err)
	}
	<-seen.entered // The first change is in the listener and two are queued.

	var closers sync.WaitGroup
	done := make(chan struct{})
	for range 4 {
		closers.Go(store.Close)
	}
	go func() { closers.Wait(); close(done) }()
	select {
	case <-done:
		t.Fatal("Close returned while a listener could still use the database")
	case <-time.After(20 * time.Millisecond):
	}
	close(seen.release)
	<-done
	require.Len(t, seen.kinds(), 3)
	require.False(t, inner.closed, "the store is borrowed from its database manager")

	// A late write still reaches the database. Nobody is left to observe it.
	item.Confidence = 0.1
	saved, err := store.UpsertBelief(t.Context(), item)
	require.NoError(t, err)
	require.InDelta(t, 0.1, saved.Confidence, 1e-9)
	require.Equal(t, uint64(1), store.DroppedEvents())
	require.Len(t, seen.kinds(), 3)
}

func TestNotifyingStoreCountsOverflow(t *testing.T) {
	t.Parallel()
	store := belief.NewNotifyingStore(databases.NewMemoryBeliefStore(), 1)
	seen := &changeRecorder{entered: make(chan struct{}, 8), release: make(chan struct{})}
	store.RegisterListener(seen)
	item := seedBelief(t, store)
	for i, confidence := range []float64{0.6, 0.4, 0.2} {
		item.Confidence = confidence
		_, err := store.UpsertBelief(t.Context(), item)
		require.NoError(t, err)
		if i == 0 {
			<-seen.entered
		}
	}
	require.Equal(t, uint64(1), store.DroppedEvents())
	close(seen.release)
	store.Close()
	require.Len(t, seen.kinds(), 2)
}

func TestNotifyingStoreFailedWriteEmitsNothing(t *testing.T) {
	t.Parallel()
	inner := &closableStore{Store: databases.NewMemoryBeliefStore()}
	store := belief.NewNotifyingStore(inner, 0)
	seen := &changeRecorder{}
	store.RegisterListener(seen)
	item := seedBelief(t, store)
	inner.err = errors.New("disk full")
	item.Status = belief.BeliefStatusRetracted
	_, err := store.UpsertBelief(t.Context(), item)
	require.ErrorIs(t, err, inner.err)
	store.Close()
	require.Empty(t, seen.kinds())
}

func TestNilNotifyingStoreIsInert(t *testing.T) {
	t.Parallel()
	var store *belief.NotifyingStore
	store.RegisterListener(&changeRecorder{})
	store.Close()
	require.Zero(t, store.DroppedEvents())
	item, err := store.UpsertBelief(t.Context(), belief.Belief{ID: "kept"})
	require.NoError(t, err)
	require.Equal(t, "kept", item.ID)
}
