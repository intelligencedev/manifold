package databases

import (
	"context"
	"manifold/internal/persistence"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChatMessageContract(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"memory", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			ctx := t.Context()
			var store persistence.ChatStore
			if backend == "sqlite" {
				store = NewSQLiteChatStore(openTestSQLite(t))
			} else {
				store = newMemoryChatStore()
			}
			require.NoError(t, store.Init(ctx))
			const session = "fixture"
			_, err := store.EnsureSession(ctx, nil, session, "demo")
			require.NoError(t, err)
			now := time.Date(2025, 1, 1, 0, 0, 0, 123456789, time.UTC)
			first := persistence.ChatMessage{ID: "first", Role: "user", Content: "question", CreatedAt: now}
			last := persistence.ChatMessage{ID: "last", Role: "assistant", Content: "answer", CreatedAt: now}
			batch := []persistence.ChatMessage{first, first, last}
			require.NoError(t, store.AppendMessagesOnce(ctx, nil, session, batch, "answer", "new"))
			require.NoError(t, store.AppendMessagesOnce(ctx, nil, session, []persistence.ChatMessage{first}, "older", "old"))
			got, err := store.ListMessages(ctx, nil, session, 0)
			require.NoError(t, err)
			require.Len(t, got, 2)
			require.Equal(t, first.ID, got[0].ID)
			require.Equal(t, last.ID, got[1].ID)
			require.True(t, now.Equal(got[0].CreatedAt))
			current, err := store.GetSession(ctx, nil, session)
			require.NoError(t, err)
			require.Nil(t, current.UserID)
			require.Equal(t, "new", current.Model)
			require.Equal(t, "answer", current.LastMessagePreview)
			require.Equal(t, first, batch[0])
			pages := store.(interface {
				ListMessagesBefore(context.Context, *int64, string, string, int) ([]persistence.ChatMessage, error)
			})
			page, err := pages.ListMessagesBefore(ctx, nil, session, last.ID, 1)
			require.NoError(t, err)
			require.Equal(t, got[:1], page)
			require.NoError(t, store.DeleteMessagesAfter(ctx, nil, session, first.ID, false))
			after, err := store.ListMessages(ctx, nil, session, 0)
			require.NoError(t, err)
			require.Equal(t, page, after)
			require.NoError(t, store.DeleteMessagesAfter(ctx, nil, session, first.ID, true))
			after, err = store.ListMessages(ctx, nil, session, 0)
			require.NoError(t, err)
			require.Empty(t, after)
		})
	}
}
