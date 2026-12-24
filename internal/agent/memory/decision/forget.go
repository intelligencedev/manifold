package decision

import (
	"context"
	"strings"
)

const forgetListLimit = 10000

// ForgetEpisodes withdraws what deleted runs contributed to decisions. A
// decision that no other run proposed, and no person decided, is revoked, and
// proposals still waiting from those runs are rejected.
func ForgetEpisodes(ctx context.Context, store Store, tenantID int64, episodeIDs []string) error {
	if store == nil || len(episodeIDs) == 0 {
		return nil
	}
	gone := make(map[string]bool, len(episodeIDs))
	for _, id := range episodeIDs {
		gone[id] = true
	}
	candidates, err := store.ListCandidates(ctx, CandidateQuery{TenantID: tenantID, Limit: forgetListLimit})
	if err != nil {
		return err
	}
	key := func(c Candidate) string { return c.ScopeID + "\x00" + c.StatementHash }
	supported := map[string]bool{}
	for _, c := range candidates {
		if !gone[c.EpisodeID] && c.ValidationStatus != CandidateValidationRejected {
			supported[key(c)] = true
		}
	}
	service := &Service{Store: store}
	for _, c := range candidates {
		if !gone[c.EpisodeID] || supported[key(c)] || c.ValidationStatus == CandidateValidationRejected {
			continue
		}
		if c.AcceptedDecisionID == "" {
			c.ValidationStatus = CandidateValidationRejected
			c.RejectionReason = "source memory deleted"
			if _, err := store.RecordCandidate(ctx, c); err != nil {
				return err
			}
			continue
		}
		item, found, err := store.GetDecision(ctx, tenantID, c.AcceptedDecisionID)
		if err != nil {
			return err
		}
		if !found || strings.HasPrefix(item.DecidedBy, "human:") || !validTransition(item.Status, DecisionStatusRevoked, TriggerOperator) {
			continue
		}
		if _, err := service.RevokeDecision(ctx, tenantID, item.ID, "source memory deleted", nil); err != nil {
			return err
		}
	}
	return nil
}
