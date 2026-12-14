package agent

import (
	"context"
	"manifold/internal/llm"
	"testing"

	"github.com/stretchr/testify/require"
)

type invalidCounter int

func (c invalidCounter) CountTokens(context.Context, string) (int, error) { return int(c), nil }
func (c invalidCounter) CountMessagesTokens(context.Context, []llm.Message) (int, error) {
	return int(c), nil
}

func TestInvalidCountsUseHeuristic(t *testing.T) {
	t.Parallel()
	msgs := []llm.Message{{Role: "user", Content: "test input"}}
	for _, n := range []int{-1, 0} {
		e := Engine{Tokenizer: invalidCounter(n)}
		require.Equal(t, llm.EstimateTokens(msgs[0].Content), e.countTokens(t.Context(), msgs[0].Content))
		require.Equal(t, llm.EstimateTokensForMessages(msgs), e.countMessagesTokens(t.Context(), msgs))
	}
}

func TestProviderChangeDetachesOldTokenizer(t *testing.T) {
	t.Parallel()
	old := &fakeTokenizer{}
	e := Engine{Tokenizer: old}
	e.AttachTokenizer(struct{}{}, nil)
	require.Equal(t, llm.EstimateTokens("hello"), e.countTokens(t.Context(), "hello"))
	require.Zero(t, old.countCalls)
}
