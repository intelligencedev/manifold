package agentd

import (
	"context"
	"errors"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/graphscope"
)

// derivedForgetter withdraws the beliefs and decisions that rest only on the
// runs behind a memory the user deleted, with their policy and graph copies.
type derivedForgetter struct{ app *app }

// ForgetDerived implements memory.DerivedForgetter.
func (f derivedForgetter) ForgetDerived(ctx context.Context, userID int64, entryIDs []string) error {
	a := f.app
	if a == nil || a.mgr == nil || a.mgr.Belief == nil {
		return nil
	}
	episodes, err := belief.ForgetEpisodes(ctx, a.mgr.Belief, userID, entryIDs, a.forgetBeliefCopies)
	if err != nil {
		return err
	}
	ids := make([]string, len(episodes))
	for i, episode := range episodes {
		ids[i] = episode.ID
	}
	return decision.ForgetEpisodes(ctx, a.mgr.Decision, userID, ids)
}

func (a *app) forgetBeliefCopies(ctx context.Context, item belief.Belief, episodes []belief.Episode) error {
	var errs []error
	if a.transitService != nil && (item.Enforcement == belief.EnforcementSoftPolicy || item.Enforcement == belief.EnforcementHardConstraint) {
		if _, key := policyRecordForBelief(item, belief.Promotion{}); key != "" {
			errs = append(errs, a.transitService.DeleteMemory(ctx, item.TenantID, []string{key}))
		}
	}
	if a.ragService != nil {
		if graph := a.ragService.MagmaService(); graph != nil {
			for _, episode := range episodes {
				tenant := graphscope.Tenant(item.TenantID, episode.ProjectID, episode.SessionID)
				_, err := graph.DeleteEvent(ctx, "event:"+tenant+":belief:"+item.ID)
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}
