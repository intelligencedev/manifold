package belief

import (
	"context"
	"fmt"
	"time"
)

// EpisodeForgetter is implemented by stores that can withdraw what a deleted
// memory's runs contributed.
type EpisodeForgetter interface {
	ListEpisodesByEvolvingEntry(ctx context.Context, tenantID int64, entryIDs []string) ([]Episode, error)
	DeleteEvidence(ctx context.Context, tenantID int64, ids []string) error
}

// RetractHook removes copies of a belief held elsewhere. It receives the runs
// that the belief's evidence came from.
type RetractHook func(ctx context.Context, item Belief, episodes []Episode) error

const (
	forgetListLimit = 10000
	forgottenReason = "source memory deleted"
)

// ForgetEpisodes withdraws the evidence from the runs behind the named evolving
// memories. A belief with no other support, and no operator approval, is
// retracted, as are copies promoted from it that have none of their own. It
// returns the runs it found. A failed call can be repeated.
func ForgetEpisodes(ctx context.Context, store Store, tenantID int64, entryIDs []string, onRetract RetractHook) ([]Episode, error) {
	forgetter, ok := store.(EpisodeForgetter)
	if !ok || len(entryIDs) == 0 {
		return nil, nil
	}
	episodes, err := forgetter.ListEpisodesByEvolvingEntry(ctx, tenantID, entryIDs)
	if err != nil || len(episodes) == 0 {
		return nil, err
	}
	deleted := make(map[string]Episode, len(episodes))
	var affected []string
	seen := map[string]bool{}
	for _, episode := range episodes {
		deleted[episode.ID] = episode
		evidence, err := store.ListEvidence(ctx, EvidenceQuery{TenantID: tenantID, EpisodeID: episode.ID, Limit: forgetListLimit})
		if err != nil {
			return nil, err
		}
		for _, e := range evidence {
			if !seen[e.BeliefID] {
				seen[e.BeliefID] = true
				affected = append(affected, e.BeliefID)
			}
		}
	}

	var withdrawn, retracted []string
	for _, id := range affected {
		evidence, err := store.ListEvidence(ctx, EvidenceQuery{TenantID: tenantID, BeliefID: id, Limit: forgetListLimit})
		if err != nil {
			return nil, err
		}
		item, found, err := store.GetBelief(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		var from []Episode
		supported, lostSupport := 0, false
		item.EvidenceFor, item.EvidenceAgainst = 0, 0
		for _, e := range evidence {
			episode, gone := deleted[e.EpisodeID]
			if gone {
				withdrawn = append(withdrawn, e.ID)
				from = append(from, episode)
				lostSupport = lostSupport || e.Polarity != EvidencePolarityAgainst
				continue
			}
			if e.Polarity == EvidencePolarityAgainst {
				item.EvidenceAgainst++
			} else {
				item.EvidenceFor++
				supported++
			}
		}
		retract := lostSupport && supported == 0 && item.ReviewState != ReviewStateOperatorApproved
		if retract {
			if err := retractBelief(ctx, &item, from, onRetract); err != nil {
				return nil, err
			}
			retracted = append(retracted, item.ID)
		}
		if _, err := store.UpsertBelief(ctx, item); err != nil {
			return nil, err
		}
	}
	if err := retractPromoted(ctx, store, tenantID, retracted, episodes, onRetract); err != nil {
		return nil, err
	}
	// Evidence goes last, so that a repeated call still finds what to do.
	if err := forgetter.DeleteEvidence(ctx, tenantID, withdrawn); err != nil {
		return nil, fmt.Errorf("delete belief evidence: %w", err)
	}
	return episodes, nil
}

func retractBelief(ctx context.Context, item *Belief, episodes []Episode, onRetract RetractHook) error {
	if onRetract != nil {
		if err := onRetract(ctx, *item, episodes); err != nil {
			return err
		}
	}
	item.Status = BeliefStatusRetracted
	item.Metadata = cloneMap(item.Metadata)
	item.Metadata["retractionReason"] = forgottenReason
	item.Metadata["retractedAt"] = time.Now().UTC().Format(time.RFC3339)
	return nil
}

// retractPromoted follows promotions, which copy a belief without its evidence.
func retractPromoted(ctx context.Context, store Store, tenantID int64, sources []string, episodes []Episode, onRetract RetractHook) error {
	if len(sources) == 0 {
		return nil
	}
	promotions, err := store.ListPromotions(ctx, PromotionQuery{TenantID: tenantID, Limit: forgetListLimit})
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for len(sources) > 0 {
		source := sources[0]
		sources = sources[1:]
		for _, promotion := range promotions {
			from, _ := promotion.Metadata["sourceBeliefId"].(string)
			if from != source || done[promotion.BeliefID] {
				continue
			}
			done[promotion.BeliefID] = true
			evidence, err := store.ListEvidence(ctx, EvidenceQuery{TenantID: tenantID, BeliefID: promotion.BeliefID, Polarity: EvidencePolarityFor, Limit: 1})
			if err != nil {
				return err
			}
			item, found, err := store.GetBelief(ctx, tenantID, promotion.BeliefID)
			if err != nil {
				return err
			}
			if !found || len(evidence) > 0 || item.ReviewState == ReviewStateOperatorApproved {
				continue
			}
			if err := retractBelief(ctx, &item, episodes, onRetract); err != nil {
				return err
			}
			if _, err := store.UpsertBelief(ctx, item); err != nil {
				return err
			}
			sources = append(sources, item.ID)
		}
	}
	return nil
}
