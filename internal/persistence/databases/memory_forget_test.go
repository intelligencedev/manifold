package databases

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
)

func TestForgetEpisodesKeepsBeliefsWithOtherSupport(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]belief.Store{
		"memory": NewMemoryBeliefStore(), "sqlite": NewSQLiteBeliefStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			require.NoError(t, store.Init(ctx))
			scope, err := store.EnsureScope(ctx, belief.Scope{Kind: belief.ScopeKindObjective, Path: "p/o", Label: "o"})
			require.NoError(t, err)
			wider, err := store.EnsureScope(ctx, belief.Scope{Kind: belief.ScopeKindProject, Path: "p", Label: "p"})
			require.NoError(t, err)
			episode := func(entry string) belief.Episode {
				e, err := store.UpsertEpisode(ctx, belief.Episode{ScopeID: scope.ID, ProjectID: "p", ObjectiveID: "o", EvolvingEntryID: entry})
				require.NoError(t, err)
				return e
			}
			deleted, kept := episode("gone"), episode("stays")
			apply := func(e belief.Episode, statement string) belief.Belief {
				item, err := belief.ApplyCandidate(ctx, store, e, belief.Candidate{Statement: statement, Confidence: 0.9})
				require.NoError(t, err)
				return item
			}
			alone := apply(deleted, "only the deleted run said this")
			apply(deleted, "both runs said this")
			shared := apply(kept, "both runs said this")
			promoted := alone
			promoted.ID, promoted.ScopeID = "", wider.ID
			promoted, err = store.UpsertBelief(ctx, promoted)
			require.NoError(t, err)
			_, err = store.RecordPromotion(ctx, belief.Promotion{
				BeliefID: promoted.ID, FromScope: scope.ID, ToScope: wider.ID, Reason: "r",
				Metadata: map[string]any{"sourceBeliefId": alone.ID},
			})
			require.NoError(t, err)

			var removed []string
			hook := func(_ context.Context, item belief.Belief, _ []belief.Episode) error {
				removed = append(removed, item.ID)
				return nil
			}
			episodes, err := belief.ForgetEpisodes(ctx, store, 0, []string{"gone"}, hook)
			require.NoError(t, err)
			require.Len(t, episodes, 1)
			require.ElementsMatch(t, []string{alone.ID, promoted.ID}, removed)
			check := func(id string, status belief.BeliefStatus, evidence int) {
				item, found, err := store.GetBelief(ctx, 0, id)
				require.NoError(t, err)
				require.True(t, found)
				require.Equal(t, status, item.Status)
				require.Equal(t, evidence, item.EvidenceFor)
			}
			check(alone.ID, belief.BeliefStatusRetracted, 0)
			check(shared.ID, belief.BeliefStatusActive, 1)
			check(promoted.ID, belief.BeliefStatusRetracted, promoted.EvidenceFor)
			// A repeat changes nothing.
			_, err = belief.ForgetEpisodes(ctx, store, 0, []string{"gone"}, hook)
			require.NoError(t, err)
			require.Len(t, removed, 2)
		})
	}
}

func TestForgetEpisodesRevokesDecisions(t *testing.T) {
	t.Parallel()
	for name, store := range map[string]decision.Store{
		"memory": NewMemoryDecisionStore(), "sqlite": NewSQLiteDecisionStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			require.NoError(t, store.Init(ctx))
			record := func(episode, statement, decidedBy string) (decision.Decision, decision.Candidate) {
				item, err := store.UpsertDecision(ctx, decision.Decision{
					ScopeID: "s", Statement: statement, StatementHash: statement, DecidedBy: decidedBy, Status: decision.DecisionStatusActive,
				})
				require.NoError(t, err)
				c, err := store.RecordCandidate(ctx, decision.Candidate{
					EpisodeID: episode, ScopeID: "s", Statement: statement, StatementHash: statement,
					AcceptedDecisionID: item.ID, ValidationStatus: decision.CandidateValidationAccepted,
				})
				require.NoError(t, err)
				return item, c
			}
			alone, _ := record("gone", "alone", "agent:decision_distiller")
			human, _ := record("gone", "human", "human:0")
			record("stays", "shared", "agent:decision_distiller")
			shared, _ := record("gone", "shared", "agent:decision_distiller")
			pending, err := store.RecordCandidate(ctx, decision.Candidate{EpisodeID: "gone", ScopeID: "s", Statement: "pending", StatementHash: "pending"})
			require.NoError(t, err)

			require.NoError(t, decision.ForgetEpisodes(ctx, store, 0, []string{"gone"}))
			status := func(id string) decision.DecisionStatus {
				item, _, err := store.GetDecision(ctx, 0, id)
				require.NoError(t, err)
				return item.Status
			}
			require.Equal(t, decision.DecisionStatusRevoked, status(alone.ID))
			require.Equal(t, decision.DecisionStatusActive, status(human.ID))
			require.Equal(t, decision.DecisionStatusActive, status(shared.ID))
			got, _, err := store.GetCandidate(ctx, 0, pending.ID)
			require.NoError(t, err)
			require.Equal(t, decision.CandidateValidationRejected, got.ValidationStatus)
		})
	}
}
