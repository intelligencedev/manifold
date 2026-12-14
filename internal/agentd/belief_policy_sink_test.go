package agentd

import (
	"encoding/json"
	"testing"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/persistence/databases"
	"manifold/internal/policy"
	"manifold/internal/transit"

	"github.com/stretchr/testify/require"
)

func TestBeliefPolicyPromotionRemainsProposed(t *testing.T) {
	t.Parallel()
	svc := transit.NewService(transit.ServiceConfig{Store: databases.NewMemoryTransitStore()})
	sink := beliefPolicySink{service: svc}
	item := belief.Belief{ID: "b1", TenantID: 7, Statement: "Prefer local results"}
	ctx := t.Context()
	require.NoError(t, sink.UpsertPolicyForBelief(ctx, item, belief.Promotion{}))
	item.Metadata = map[string]any{"projectId": "local", "agentRole": "Reviewer"}
	key := policy.PolicyProjectRoleKey("local", "reviewer", item.ID)
	for _, statement := range []string{item.Statement, "Prefer reviewed results"} {
		item.Statement = statement
		require.NoError(t, sink.UpsertPolicyForBelief(ctx, item, belief.Promotion{}))
		rows, err := svc.GetMemory(ctx, 7, []string{key})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		var record policy.Record
		require.NoError(t, json.Unmarshal([]byte(rows[0].Value), &record))
		require.Equal(t, statement, record.Statement)
		require.Equal(t, policy.ApprovalProposed, record.ApprovalState)
		require.Equal(t, []string{"reviewer"}, record.Targets.Roles)
	}
	rows, err := svc.GetMemory(ctx, 8, []string{key})
	require.NoError(t, err)
	require.Empty(t, rows)
}
