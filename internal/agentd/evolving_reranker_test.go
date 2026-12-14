package agentd

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory"
	"manifold/internal/rag/retrieve"
)

type rerankFunc func(context.Context, string, []retrieve.RetrievedItem) ([]retrieve.RetrievedItem, error)

func (f rerankFunc) Rerank(ctx context.Context, q string, in []retrieve.RetrievedItem) ([]retrieve.RetrievedItem, error) {
	return f(ctx, q, in)
}

func TestMemoryRerankerPreservesIdentityAndFallback(t *testing.T) {
	t.Parallel()
	first := &memory.MemoryEntry{ID: "first", Input: " task ", MemoryType: memory.MemoryFactual, Scope: memory.MemoryScopeSession, Feedback: " approved ", Summary: "lesson", StrategyCard: "plan", Output: strings.Repeat("文", 270)}
	second := &memory.MemoryEntry{ID: "second"}
	in := []memory.ScoredMemoryEntry{{Entry: first, Score: 1}, {Entry: second, Score: 2, Dense: 3, HasDense: true}}
	called := 0
	ranker := evolvingMemoryRAGReranker{reranker: rerankFunc(func(_ context.Context, q string, rows []retrieve.RetrievedItem) ([]retrieve.RetrievedItem, error) {
		called++
		require.Equal(t, "query", q)
		require.Len(t, rows, 2)
		require.Equal(t, map[string]string{"scope": "session", "memory_type": "factual"}, rows[0].Metadata)
		require.True(t, utf8.ValidString(rows[0].Text))
		require.Equal(t, "Task: task\nOutcome: approved\nReusable lesson: lesson\nStrategy: plan\nResult: "+strings.Repeat("文", 266)+"...", rows[0].Text)
		return []retrieve.RetrievedItem{{ID: "foreign", Score: 99}, {ID: "first", Score: math.NaN()}, {ID: "second", Score: 0}, {ID: "second", Score: 90}}, nil
	})}
	out, err := ranker.RerankEvolvingMemory(t.Context(), "query", in)
	require.NoError(t, err)
	require.Len(t, out, 2)
	require.Same(t, second, out[0].Entry)
	require.True(t, out[0].HasRerank)
	require.Zero(t, out[0].Score)
	require.Equal(t, 3.0, out[0].Dense)
	require.Equal(t, in[0], out[1])
	require.Equal(t, 2.0, in[1].Score)
	require.False(t, in[1].HasRerank)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err = ranker.RerankEvolvingMemory(ctx, "query", in)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, in, out)
	for _, items := range [][]memory.ScoredMemoryEntry{nil, in[:1], {in[0], {}}, {in[0], in[0]}} {
		out, err = ranker.RerankEvolvingMemory(t.Context(), "query", items)
		require.NoError(t, err)
		require.Equal(t, items, out)
	}
	require.Equal(t, 1, called)
	late, cancelLate := context.WithCancel(t.Context())
	defer cancelLate()
	ranker.reranker = rerankFunc(func(context.Context, string, []retrieve.RetrievedItem) ([]retrieve.RetrievedItem, error) {
		cancelLate()
		return nil, nil
	})
	out, err = ranker.RerankEvolvingMemory(late, "query", in)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, in, out)
	failed := errors.New("unavailable")
	ranker.reranker = rerankFunc(func(context.Context, string, []retrieve.RetrievedItem) ([]retrieve.RetrievedItem, error) {
		return nil, failed
	})
	out, err = ranker.RerankEvolvingMemory(t.Context(), "query", in)
	require.ErrorIs(t, err, failed)
	require.Equal(t, in, out)
}
