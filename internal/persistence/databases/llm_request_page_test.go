package databases

import (
	"context"
	"testing"
	"time"

	"manifold/internal/persistence"

	"github.com/stretchr/testify/require"
)

// Fail the test if the count path tries to materialize conversation history.
type pageOnlyChatStore struct {
	*sqliteChatStore
	t *testing.T
}

func (s pageOnlyChatStore) ListMessages(context.Context, *int64, string, int) ([]persistence.ChatMessage, error) {
	s.t.Fatal("request counts must not load conversation history")
	return nil, nil
}

func TestPageRequestCounts(t *testing.T) {
	for _, backend := range []string{"sqlite", "memory"} {
		t.Run(backend, func(t *testing.T) {
			ctx := t.Context()
			var chat persistence.ChatStore
			var store persistence.LLMRequestStore
			if backend == "sqlite" {
				db := openTestSQLite(t)
				chat = pageOnlyChatStore{&sqliteChatStore{db: db}, t}
				store = NewSQLiteLLMRequestStore(db, chat)
			} else {
				chat = newMemoryChatStore()
				store = NewMemoryLLMRequestStore(chat)
			}
			owner := int64(7)
			_, err := chat.EnsureSession(ctx, &owner, "s", "Session")
			require.NoError(t, err)
			// Equal timestamps exercise the insertion-order tie break, including a
			// parent outside the page with an intervening tool message.
			msgs := []persistence.ChatMessage{
				{ID: "u1", Role: "user"}, {ID: "tool", Role: "tool"}, {ID: "a1", Role: "assistant"}, {ID: "a2", Role: "assistant"},
				{ID: "u2", Role: "user"}, {ID: "a3", Role: "assistant"},
			}
			for i := range msgs {
				msgs[i].CreatedAt = time.Unix(1000, 0).UTC()
			}
			require.NoError(t, chat.AppendMessages(ctx, &owner, "s", msgs, "", ""))
			for _, req := range []persistence.LLMRequest{
				{ID: "p1", ParentUserMessageID: "u1"}, {ID: "p2", ParentUserMessageID: "u1"},
				{ID: "child", MessageID: "a2", CallID: "delegation", AgentID: "helper"},
				{ID: "d1", MessageID: "a2", AgentID: "editor", ParentUserMessageID: "u1"},
			} {
				req.SessionID = "s"
				require.NoError(t, store.AppendLLMRequest(ctx, req))
			}
			for _, page := range [][]persistence.ChatMessage{msgs, msgs[2:]} {
				counts, err := store.SummarizePageRequests(ctx, &owner, "s", page)
				require.NoError(t, err)
				require.Equal(t, 2, counts["a1"].Count)
				require.Equal(t, 2, counts["a2"].Count)
				require.Equal(t, "editor", counts["a2"].AgentName)
				require.Empty(t, counts["a1"].AgentName)
				require.Zero(t, counts["a3"])
			}
			other := int64(8)
			_, err = store.SummarizePageRequests(ctx, &other, "s", msgs)
			require.Error(t, err)
		})
	}
}
