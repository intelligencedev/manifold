package agentd

import (
	"os"
	"testing"

	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"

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
	got, found, err := store.Load(7, zeromem.NewHashEmbedder())
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, want, got)
}

func TestZeroMemSnapshotStoreIgnoresEmbedderMismatch(t *testing.T) {
	t.Parallel()
	store := newZeroMemSnapshotStore(t.TempDir())
	require.NoError(t, store.Save(7, zeromem.Snapshot{Version: 1, Embedder: "old"}))
	_, found, err := store.Load(7, zeromem.NewHashEmbedder())
	require.NoError(t, err)
	require.False(t, found)
}

func TestEmbeddingIdentityDoesNotExposeEndpoint(t *testing.T) {
	t.Parallel()
	cfg := config.EmbeddingConfig{Enabled: true, BaseURL: "https://fixture.invalid/private-tenant?key=private-token", Model: "private-model"}
	embedder := newZeroMemEmbedder(cfg)
	key := embedder.ID()
	require.NotContains(t, key, "private")
	require.NotContains(t, key, "fixture.invalid")
	require.Equal(t, key, newZeroMemEmbedder(cfg).ID())
	cfg.BaseURL += "-other"
	require.NotEqual(t, key, newZeroMemEmbedder(cfg).ID())
	cfg.BaseURL = "https://fixture.invalid/a-b"
	cfg.Model = "c"
	first := newZeroMemEmbedder(cfg).ID()
	cfg.BaseURL = "https://fixture.invalid/a"
	cfg.Model = "b-c"
	require.NotEqual(t, first, newZeroMemEmbedder(cfg).ID())
}

func TestLegacySnapshotReusesMatchingVectors(t *testing.T) {
	t.Parallel()
	store := newZeroMemSnapshotStore(t.TempDir())
	cfg := config.EmbeddingConfig{Enabled: true, BaseURL: "https://fixture.invalid/private", Model: "private-model"}
	legacy := zeromem.Snapshot{Version: 1, Embedder: "svc-https://fixture.invalid/private-private-model", Turns: []zeromem.SnapshotTurn{{Vector: []float32{0, 1}}}}
	require.NoError(t, store.Save(7, legacy))
	embedder := newZeroMemEmbedder(cfg)
	cfg.Model = "other"
	_, ok, err := store.Load(7, newZeroMemEmbedder(cfg))
	require.NoError(t, err)
	require.False(t, ok)
	got, ok, err := store.Load(7, embedder)
	require.NoError(t, err)
	require.True(t, ok)
	legacy.Embedder = embedder.ID()
	require.Equal(t, legacy, got)
	require.NoError(t, store.Save(7, got))
	data, err := os.ReadFile(store.path(7))
	require.NoError(t, err)
	require.NotContains(t, string(data), "private")
}
