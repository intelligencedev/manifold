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

func TestZeroMemIngestionScope(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	owner, other := int64(3), int64(9)
	store := newPromptHandlerChatStore()
	for _, tc := range []struct {
		id   string
		user *int64
	}{{"account", &owner}, {"other", &other}, {"legacy", nil}} {
		_, err := store.EnsureSessionKind(ctx, tc.user, tc.id, tc.id, persist.ChatSessionKindChat)
		require.NoError(t, err)
		row := persist.ChatMessage{ID: tc.id, Role: "user", ProjectID: "p", SessionID: tc.id, CreatedAt: time.Unix(1, 2), Content: "same words"}
		require.NoError(t, store.AppendMessages(ctx, tc.user, tc.id, []persist.ChatMessage{row}, "", ""))
		row.ID = "wrong-session-" + tc.id
		row.SessionID = "other-session"
		require.NoError(t, store.AppendMessages(ctx, tc.user, tc.id, []persist.ChatMessage{row}, "", ""))
	}
	for _, tc := range []struct {
		auth bool
		id   int64
		want string
	}{{true, owner, "account"}, {false, 0, "legacy"}} {
		svc := newZeroMemService(store, config.EmbeddingConfig{}, tc.auth)
		defer svc.close()
		require.NoError(t, svc.syncUser(ctx, tc.id))
		turns := svc.indexFor(tc.id).Snapshot().Turns
		require.Len(t, turns, 1)
		require.Equal(t, tc.want, turns[0].Turn.ID)
		require.Equal(t, "p", turns[0].Turn.ProjectID)
		stale := zeromem.Turn{SessionID: "other", ID: "other", ProjectID: "p", Speaker: "user", Text: "same words"}
		live, err := svc.liveTurns(ctx, memory.ZeroMemRequest{UserID: tc.id, ProjectID: "p"}, []zeromem.Turn{stale, turns[0].Turn})
		require.NoError(t, err)
		require.Equal(t, map[string]bool{tc.want: true}, live)
		live, err = svc.liveTurns(ctx, memory.ZeroMemRequest{UserID: tc.id, ProjectID: "unrelated"}, []zeromem.Turn{turns[0].Turn})
		require.NoError(t, err)
		require.Empty(t, live)
	}
}

func TestZeroMemRemovedContentInvalidatesTurn(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newPromptHandlerChatStore()
	_, err := store.EnsureSessionKind(ctx, nil, "s", "Session", persist.ChatSessionKindChat)
	require.NoError(t, err)
	require.NoError(t, store.AppendMessages(ctx, nil, "s", []persist.ChatMessage{{ID: "a", Role: "user", Content: "first value", CreatedAt: time.Unix(42, 0)}}, "", ""))
	svc := newZeroMemService(store, config.EmbeddingConfig{}, false)
	defer svc.close()
	require.NoError(t, svc.syncUser(ctx, 0))
	require.Equal(t, 1, svc.indexFor(0).Stats().Turns)
	store.messages["s"][0].Content = " "
	require.NoError(t, svc.syncUser(ctx, 0))
	require.Zero(t, svc.indexFor(0).Stats().Turns)
}
