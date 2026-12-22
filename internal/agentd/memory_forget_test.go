package agentd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/persistence/databases"
)

func TestDerivedForgetter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	require.NoError(t, derivedForgetter{}.ForgetDerived(ctx, 0, []string{"a"}))

	beliefs := databases.NewMemoryBeliefStore()
	scope, err := beliefs.EnsureScope(ctx, belief.Scope{Kind: belief.ScopeKindObjective, Path: "p/o"})
	require.NoError(t, err)
	episode, err := beliefs.UpsertEpisode(ctx, belief.Episode{ScopeID: scope.ID, EvolvingEntryID: "a"})
	require.NoError(t, err)
	item, err := belief.ApplyCandidate(ctx, beliefs, episode, belief.Candidate{Statement: "use the staging cluster", Confidence: 0.9})
	require.NoError(t, err)

	a := &app{mgr: &databases.Manager{Belief: beliefs, Decision: databases.NewMemoryDecisionStore()}}
	require.NoError(t, derivedForgetter{app: a}.ForgetDerived(ctx, 0, []string{"a"}))
	got, _, err := beliefs.GetBelief(ctx, 0, item.ID)
	require.NoError(t, err)
	require.Equal(t, belief.BeliefStatusRetracted, got.Status)
}
