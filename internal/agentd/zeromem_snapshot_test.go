package agentd

import (
	"testing"

	"manifold/internal/agent/memory/zeromem"

	"github.com/stretchr/testify/require"
)

func TestZeroMemSnapshotStoreRoundTrip(t *testing.T) {
	t.Parallel()
	store := newZeroMemSnapshotStore(t.TempDir())
	want := zeromem.Snapshot{
		Version:  1,
		Embedder: "hash-v1-256",
		Revision: 2,
		Turns: []zeromem.SnapshotTurn{{
			Turn:   zeromem.Turn{ID: "turn-1", SessionID: "session-1", Speaker: "user", Text: "hello", TS: 1},
			Vector: []float32{1, 0},
		}},
		SourceVersions: map[string]string{"transit:key": "1:2:true:value"},
	}
	require.NoError(t, store.Save(7, want))
	got, found, err := store.Load(7, "hash-v1-256")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, want, got)
}

func TestZeroMemSnapshotStoreIgnoresEmbedderMismatch(t *testing.T) {
	t.Parallel()
	store := newZeroMemSnapshotStore(t.TempDir())
	require.NoError(t, store.Save(7, zeromem.Snapshot{Version: 1, Embedder: "old"}))
	_, found, err := store.Load(7, "new")
	require.NoError(t, err)
	require.False(t, found)
}
