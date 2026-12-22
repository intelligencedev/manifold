package databases

import (
	"context"
	"testing"
	"time"

	"manifold/internal/agent/memory"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Edits and deletes must reach chats that are not loaded, and stay deleted.
func TestEvolvingEditsReachStoredChats(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)
	store := NewSQLiteEvolvingMemoryStore(db)
	require.NoError(t, store.(interface{ Init(context.Context) error }).Init(ctx))
	delta := store.(memory.EvolvingMemoryDeltaStore)
	ids := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}
	for i, id := range ids {
		require.NoError(t, delta.Upsert(ctx, 0, []string{"one", "two", "three"}[i], []*memory.MemoryEntry{{ID: id, Input: "lesson", CreatedAt: time.Now()}}))
	}
	em := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{SessionID: "current", Store: store, JanitorInterval: -1})
	count := func(query string) (n int) {
		t.Helper()
		require.NoError(t, db.QueryRowContext(ctx, query).Scan(&n))
		return n
	}

	require.NoError(t, em.ApplyEdits(ctx, []memory.MemoryEditOp{{Type: "UPDATE_TAG", IDs: ids[2:], Tag: "useful"}}))
	require.Equal(t, 1, count(`SELECT count(*) FROM evolving_memories WHERE session_id='three' AND json_extract(metadata,'$.tag')='useful'`))

	require.NoError(t, em.ApplyEdits(ctx, []memory.MemoryEditOp{{Type: "MERGE", IDs: ids[:2], NewSummary: "combined"}}))
	require.Equal(t, 2, count(`SELECT count(*) FROM evolving_memories`))
	require.Equal(t, 1, count(`SELECT count(*) FROM evolving_memories WHERE session_id='current' AND summary='combined'`))
	require.Equal(t, 2, count(`SELECT count(*) FROM evolving_memory_archive`))

	// Deleting the merged lesson also drops the archived originals.
	merged := em.ExportMemories()[0].ID
	removed, err := em.Delete(ctx, []string{merged, ids[2], "not-an-id"})
	require.NoError(t, err)
	require.Equal(t, 2, removed)
	em.Close()
	require.Zero(t, count(`SELECT count(*) FROM evolving_memories`))
	require.Zero(t, count(`SELECT count(*) FROM evolving_memory_archive`))
}
