package agentd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
)

// The profile has one local owner: rows carry NULL (historical) or 0. A row
// of any other owner is never indexed or served.
func TestZeroMemIngestionScope(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	local, other := systemUserID, int64(9)
	store := newPromptHandlerChatStore()
	for _, tc := range []struct {
		id   string
		user *int64
	}{{"local", &local}, {"other", &other}, {"legacy", nil}} {
		_, err := store.EnsureSessionKind(ctx, tc.user, tc.id, tc.id, persist.ChatSessionKindChat)
		require.NoError(t, err)
		row := persist.ChatMessage{ID: tc.id, Role: "user", ProjectID: "p", SessionID: tc.id, CreatedAt: time.Unix(1, 2), Content: "same words"}
		require.NoError(t, store.AppendMessages(ctx, tc.user, tc.id, []persist.ChatMessage{row}, "", ""))
		row.ID = "wrong-session-" + tc.id
		row.SessionID = "other-session"
		require.NoError(t, store.AppendMessages(ctx, tc.user, tc.id, []persist.ChatMessage{row}, "", ""))
	}
	svc := newZeroMemService(store, config.EmbeddingConfig{})
	defer svc.close()
	require.NoError(t, svc.syncUser(ctx, systemUserID))
	var ids []string
	var indexed []zeromem.Turn
	for _, turn := range svc.indexFor(systemUserID).Snapshot().Turns {
		require.Equal(t, "p", turn.Turn.ProjectID)
		ids = append(ids, turn.Turn.ID)
		indexed = append(indexed, turn.Turn)
	}
	require.ElementsMatch(t, []string{"local", "legacy"}, ids)
	stale := zeromem.Turn{SessionID: "other", ID: "other", ProjectID: "p", Speaker: "user", Text: "same words"}
	live, err := svc.liveTurns(ctx, memory.ZeroMemRequest{UserID: systemUserID, ProjectID: "p"}, append([]zeromem.Turn{stale}, indexed...))
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"local": true, "legacy": true}, live)
	live, err = svc.liveTurns(ctx, memory.ZeroMemRequest{UserID: systemUserID, ProjectID: "unrelated"}, indexed)
	require.NoError(t, err)
	require.Empty(t, live)
}

func TestZeroMemRemovedContentInvalidatesTurn(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newPromptHandlerChatStore()
	_, err := store.EnsureSessionKind(ctx, nil, "s", "Session", persist.ChatSessionKindChat)
	require.NoError(t, err)
	require.NoError(t, store.AppendMessages(ctx, nil, "s", []persist.ChatMessage{{ID: "a", Role: "user", Content: "first value", CreatedAt: time.Unix(42, 0)}}, "", ""))
	svc := newZeroMemService(store, config.EmbeddingConfig{})
	defer svc.close()
	require.NoError(t, svc.syncUser(ctx, 0))
	require.Equal(t, 1, svc.indexFor(0).Stats().Turns)
	store.messages["s"][0].Content = " "
	require.NoError(t, svc.syncUser(ctx, 0))
	require.Zero(t, svc.indexFor(0).Stats().Turns)
}
