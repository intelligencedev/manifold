package memory

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failFirstUpsertStore fails its first Upsert and records every later write.
type failFirstUpsertStore struct {
	*recordingDeltaEvolvingMemoryStore
	attempts atomic.Int32
}

func (s *failFirstUpsertStore) Upsert(ctx context.Context, uid int64, sid string, entries []*MemoryEntry) error {
	if s.attempts.Add(1) == 1 {
		return errors.New("database is locked")
	}
	return s.recordingDeltaEvolvingMemoryStore.Upsert(ctx, uid, sid, entries)
}

func TestFailedDeltaUpsertIsRetriedOnNextPersist(t *testing.T) {
	t.Parallel()
	store := &failFirstUpsertStore{recordingDeltaEvolvingMemoryStore: newRecordingDeltaEvolvingMemoryStore()}
	em := NewEvolvingMemory(EvolvingMemoryConfig{Store: store, UserID: 1, SessionID: "requeue"})
	t.Cleanup(em.Close)

	em.mu.Lock()
	em.persistDelay = 0
	em.entries = []*MemoryEntry{{ID: "kept", Input: "in", Output: "out", CreatedAt: time.Now().UTC()}}
	em.markDirtyLocked("kept")
	em.markDeletedLocked([]string{"gone"})
	em.mu.Unlock()

	em.persistDirtyEntriesAsync()
	require.Eventually(t, func() bool {
		em.mu.Lock()
		defer em.mu.Unlock()
		_, dirty := em.dirtyIDs["kept"]
		_, deleted := em.deletedIDs["gone"]
		return store.attempts.Load() == 1 && dirty && deleted
	}, 2*time.Second, 5*time.Millisecond, "a failed write must leave its IDs pending")

	em.persistDirtyEntriesAsync()
	select {
	case got := <-store.upsertCh:
		require.Len(t, got, 1)
		assert.Equal(t, "kept", got[0].ID)
	case <-time.After(2 * time.Second):
		t.Fatal("the retried upsert never ran")
	}
	select {
	case got := <-store.deleteCh:
		assert.Equal(t, []string{"gone"}, got)
	case <-time.After(2 * time.Second):
		t.Fatal("the delete skipped by the failed upsert never ran")
	}
}

func TestRequeueDeltaKeepsNewerChanges(t *testing.T) {
	t.Parallel()
	em := NewEvolvingMemory(EvolvingMemoryConfig{UserID: 1, SessionID: "requeue-order"})
	t.Cleanup(em.Close)

	em.mu.Lock()
	em.markDeletedLocked([]string{"deleted-since"})
	em.markDirtyLocked("rewritten-since")
	em.mu.Unlock()

	em.requeueDelta(
		map[string]struct{}{"deleted-since": {}, "still-dirty": {}},
		map[string]struct{}{"rewritten-since": {}, "still-deleted": {}},
	)

	em.mu.Lock()
	defer em.mu.Unlock()
	assert.Equal(t, map[string]struct{}{"rewritten-since": {}, "still-dirty": {}}, em.dirtyIDs)
	assert.Equal(t, map[string]struct{}{"deleted-since": {}, "still-deleted": {}}, em.deletedIDs)
}
