package databases

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/persistence"
)

func TestCommitSummaryRejectsStaleCheckpointAndDeletedBoundary(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		store func(*testing.T) persistence.ChatStore
	}{
		{"memory", func(*testing.T) persistence.ChatStore { return newMemoryChatStore() }},
		{"sqlite", func(t *testing.T) persistence.ChatStore { return NewSQLiteChatStore(openTestSQLite(t)) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			store := test.store(t)
			committer := store.(persistence.ChatSummaryCommitter)
			const sessionID = "summary-session"
			_, err := store.EnsureSession(ctx, nil, sessionID, "Summary")
			require.NoError(t, err)
			require.NoError(t, store.AppendMessages(ctx, nil, sessionID, []persistence.ChatMessage{
				{ID: "first", Role: "user", Content: "first fact"},
				{ID: "second", Role: "assistant", Content: "second fact"},
				{ID: "third", Role: "user", Content: "third fact"},
			}, "", "mock"))

			first := persistence.ChatSummaryCommit{LastCoveredID: "first", Summary: "first summary", Count: 1}
			require.NoError(t, committer.CommitSummary(ctx, nil, sessionID, first))
			second := persistence.ChatSummaryCommit{PreviousSummary: "first summary", PreviousCount: 1, LastCoveredID: "second", Summary: "second summary", Count: 2}
			require.NoError(t, committer.CommitSummary(ctx, nil, sessionID, second))
			require.ErrorIs(t, committer.CommitSummary(ctx, nil, sessionID, first), errSummaryHistoryChanged)
			require.NoError(t, store.DeleteMessage(ctx, nil, sessionID, "third"))
			sess, err := store.GetSession(ctx, nil, sessionID)
			require.NoError(t, err)
			require.Equal(t, "second summary", sess.Summary)
			require.NoError(t, store.DeleteMessage(ctx, nil, sessionID, "first"))
			require.ErrorIs(t, committer.CommitSummary(ctx, nil, sessionID, first), errSummaryHistoryChanged)
			sess, err = store.GetSession(ctx, nil, sessionID)
			require.NoError(t, err)
			require.Empty(t, sess.Summary)
			require.Zero(t, sess.SummarizedCount)
		})
	}
}
