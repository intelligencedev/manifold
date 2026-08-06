package agentd

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZeroMemServiceSyncsAndRetrieves(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	ctx := context.Background()
	userID := int64(7)

	_, err := store.EnsureSessionKind(ctx, &userID, "sess-1", "First", persist.ChatSessionKindChat)
	require.NoError(t, err)
	base := time.Date(2022, 2, 14, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.AppendMessages(ctx, &userID, "sess-1", []persist.ChatMessage{
		{ID: "m1", SessionID: "sess-1", Role: "user", Content: "I moved to Jersey City on February 14, 2022.", CreatedAt: base},
		{ID: "m2", SessionID: "sess-1", Role: "assistant", Content: "Congratulations on the Jersey City move!", CreatedAt: base.Add(time.Minute)},
		{ID: "m3", SessionID: "sess-1", Role: "tool", Content: "{\"ignored\": true}", CreatedAt: base.Add(2 * time.Minute)},
	}, "", ""))

	// No embedding service configured: hash embedder fallback keeps the test
	// offline and deterministic.
	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NotNil(t, svc)
	require.NoError(t, svc.syncUser(ctx, userID))

	ix := svc.indexFor(userID)
	stats := ix.Stats()
	assert.Equal(t, 2, stats.Turns, "tool messages must not be indexed")

	res, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{
		Query:  "When did I move to Jersey City?",
		UserID: userID,
	})
	require.NoError(t, err)
	assert.Greater(t, res.Items, 0)
	assert.Contains(t, res.Text, "Retrieved Conversation Evidence (Zero-Mem)")
	assert.Contains(t, res.Text, "February 14, 2022")

	// Re-sync is idempotent: message ids dedupe.
	require.NoError(t, svc.syncUser(ctx, userID))
	assert.Equal(t, 2, svc.indexFor(userID).Stats().Turns)
}

// Regression: with auth disabled, chat rows persist with a NULL user id while
// the engine runs as the synthetic system user. Scoping history queries by
// that id matched nothing, so the index stayed empty and no evidence was ever
// injected. The service must query unscoped in no-auth mode.
func TestZeroMemServiceNoAuthCrossSessionRecall(t *testing.T) {
	t.Parallel()
	db, err := sqlitep.Open(context.Background(), sqlitep.Config{
		Path:          filepath.Join(t.TempDir(), "manifold.db"),
		BusyTimeoutMs: 10000,
		WAL:           true,
		MaxOpenConns:  1,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store := databases.NewSQLiteChatStore(db)
	ctx := context.Background()

	// Conversation 1, persisted the way no-auth chat handlers do: nil user.
	_, err = store.EnsureSessionKind(ctx, nil, "conv-1", "Family facts", persist.ChatSessionKindChat)
	require.NoError(t, err)
	base := time.Now().Add(-time.Hour)
	require.NoError(t, store.AppendMessages(ctx, nil, "conv-1", []persist.ChatMessage{
		{ID: "f1", SessionID: "conv-1", Role: "user", Content: "My daughter Maribel was born on February 14, 2015.", CreatedAt: base},
		{ID: "f2", SessionID: "conv-1", Role: "assistant", Content: "Noted, Maribel's birthday is February 14, 2015.", CreatedAt: base.Add(time.Minute)},
	}, "", ""))

	// New conversation, engine running as the synthetic system user (0).
	svc := newZeroMemService(store, config.EmbeddingConfig{}, false)
	require.NotNil(t, svc)
	res, err := svc.RetrieveZeroMemEvidence(ctx, memory.ZeroMemRequest{
		Query:     "When was Maribel born?",
		UserID:    0,
		SessionID: "conv-2",
	})
	require.NoError(t, err)
	require.Greater(t, res.Items, 0, "no evidence retrieved: the no-auth scoping bug is back")
	assert.Contains(t, res.Text, "February 14, 2015")

	// The buggy configuration: auth-style scoping against NULL-user rows
	// yields an empty index. Documents why authEnabled must follow cfg.
	scoped := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NoError(t, scoped.syncUser(ctx, 0))
	assert.Equal(t, 0, scoped.indexFor(0).Stats().Turns)
}

func TestZeroMemServiceKeepsPerUserIndexes(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	svc := newZeroMemService(store, config.EmbeddingConfig{}, true)
	require.NotNil(t, svc)
	assert.NotSame(t, svc.indexFor(1), svc.indexFor(2))
	assert.Same(t, svc.indexFor(1), svc.indexFor(1))
}
