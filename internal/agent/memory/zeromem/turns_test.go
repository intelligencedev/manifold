package zeromem

import (
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTurnsAreDetached(t *testing.T) {
	t.Parallel()
	ix := NewIndex(DefaultConfig(), NewHashEmbedder(), nil)
	require.NoError(t, ix.IngestTurn(t.Context(), "turn", "s", "user", "persisted", 1))
	turns := ix.Turns()
	require.Len(t, turns, 1)
	turns[0].Text = "edited"
	require.Equal(t, "persisted", ix.Turns()[0].Text)
}

func TestSemanticOrderAndFallback(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	cfg.Semantic.Mode = "active"
	ix := NewIndex(cfg, NewHashEmbedder(), nil)
	for _, id := range []string{"alpha", "beta", "gamma"} {
		require.NoError(t, ix.IngestTurn(t.Context(), id, "s", "user", "Project dune uses cedar boards.", 1))
	}
	baseline, err := ix.Query(t.Context(), "Which boards does dune use?", 3)
	require.NoError(t, err)
	require.NotEmpty(t, baseline.Evidence)
	require.Equal(t, "evaluator_unavailable", baseline.Semantic.FallbackReason)
	ix.SetSemanticSelector(NewJevSelector(&fakeJudgmentEvaluator{err: errors.New("offline")}, cfg.Semantic))
	for range 10 {
		result, err := ix.Query(t.Context(), "Which boards does dune use?", 3)
		require.NoError(t, err)
		require.Equal(t, "evaluation_error", result.Semantic.FallbackReason)
		require.Equal(t, baseline.Evidence, result.Evidence)
	}
	selector := NewJevSelector(&fakeJudgmentEvaluator{}, cfg.Semantic)
	candidates := []SemanticCandidate{{ID: 1, Text: "same", Role: RoleMain, DeterministicScore: 1}, {ID: 2, Text: "same", Role: RoleMain, DeterministicScore: 1}}
	one, err := selector.Select(t.Context(), "same", QueryProfile{}, candidates, 2)
	require.NoError(t, err)
	require.NotEmpty(t, one.Selected)
	slices.Reverse(candidates)
	two, err := selector.Select(t.Context(), "same", QueryProfile{}, candidates, 2)
	require.NoError(t, err)
	require.Equal(t, one.Selected, two.Selected)
}
