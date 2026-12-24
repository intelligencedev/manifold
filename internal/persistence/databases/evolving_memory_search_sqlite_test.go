package databases

import (
	"context"
	"testing"
	"time"

	"manifold/internal/agent/memory"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The binary embedding must follow the JSON column, whoever writes it.
func TestEvolvingSearchEmbeddingCopy(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)
	store := NewSQLiteEvolvingMemoryStore(db).(*sqliteEvolvingMemoryStore)
	require.NoError(t, store.Init(ctx))
	near := &memory.MemoryEntry{ID: uuid.NewString(), Input: "near", RawTrace: "trace", Embedding: []float32{1, 0}, CreatedAt: time.Now()}
	far := &memory.MemoryEntry{ID: uuid.NewString(), Input: "far", Embedding: []float32{0, 1}, CreatedAt: time.Now()}
	require.NoError(t, store.Upsert(ctx, 0, "s", []*memory.MemoryEntry{near, far}))

	first := func(s *sqliteEvolvingMemoryStore) *memory.MemoryEntry {
		t.Helper()
		got, err := s.SearchTopK(ctx, 0, "other-chat", []float32{1, 0}, 1)
		require.NoError(t, err)
		require.Len(t, got, 1)
		return got[0].Entry
	}
	missing := func() (n int) {
		t.Helper()
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM evolving_memories WHERE embedding_bin IS NULL`).Scan(&n))
		return n
	}
	require.Zero(t, missing())
	require.Equal(t, near.ID, first(store).ID)
	require.Equal(t, "trace", first(store).RawTrace, "winners are loaded in full")

	// An older build rewrites only the JSON; the copy must not stay in use.
	_, err := db.ExecContext(ctx, `UPDATE evolving_memories SET embedding='[1,0]' WHERE id=?`, far.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE evolving_memories SET embedding='[0,1]' WHERE id=?`, near.ID)
	require.NoError(t, err)
	require.Equal(t, 2, missing())
	require.Equal(t, far.ID, first(store).ID, "search falls back to the JSON")

	// The next start restores the copies.
	restarted := NewSQLiteEvolvingMemoryStore(db).(*sqliteEvolvingMemoryStore)
	require.NoError(t, restarted.Init(ctx))
	require.Zero(t, missing())
	require.Equal(t, far.ID, first(restarted).ID)
}
