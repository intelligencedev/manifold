package agentd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/config"
	"manifold/internal/persistence/databases"
)

// Every chat turn configures an engine. They must share one change dispatcher,
// and quitting must let it finish marking decisions before the database closes.
func TestChatTurnsShareOneBeliefDispatcher(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.BeliefMemory.Enabled = true
	cfg.Archaeology.Enabled = true
	a := &app{cfg: cfg, mgr: &databases.Manager{
		Belief:   databases.NewMemoryBeliefStore(),
		Decision: databases.NewMemoryDecisionStore(),
	}}
	var first, second agent.Engine
	a.configureBeliefRunState(&first, 7, "one", "", "", "orchestrator")
	a.configureBeliefRunState(&second, 7, "two", "", "", "orchestrator")
	require.IsType(t, &belief.NotifyingStore{}, first.BeliefStore)
	require.Same(t, first.BeliefStore, second.BeliefStore)

	ctx := t.Context()
	fact, err := second.BeliefStore.UpsertBelief(ctx, belief.Belief{
		TenantID: 7, ScopeID: "scope", Statement: "The queue is durable.",
		Status: belief.BeliefStatusActive, Confidence: 0.9,
	})
	require.NoError(t, err)
	choice, err := second.DecisionService.CreateDecision(ctx, decision.Decision{
		TenantID: 7, ScopeID: "scope", Statement: "Retry from the queue.", Status: decision.DecisionStatusActive,
	})
	require.NoError(t, err)
	_, err = a.mgr.Decision.AddAssumption(ctx, decision.AssumptionLink{
		TenantID: 7, DecisionID: choice.ID, BeliefID: fact.ID, Criticality: decision.CriticalityLoadBearing,
		BeliefStatementAtLink: fact.Statement, BeliefConfidenceAtLink: 0.9,
	})
	require.NoError(t, err)

	fact.Status = belief.BeliefStatusRetracted
	_, err = second.BeliefStore.UpsertBelief(ctx, fact)
	require.NoError(t, err)
	a.close()
	got, found, err := a.mgr.Decision.GetDecision(ctx, 7, choice.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, decision.DecisionStatusStale, got.Status)
}
