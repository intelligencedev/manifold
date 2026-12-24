package agentd

import (
	"context"
	"net/http"
	"strings"
	"time"

	"manifold/internal/agent/memory/belief"
)

const (
	beliefSourceLimit = 50
	// beliefRewordLimit bounds how many earlier wordings are followed.
	beliefRewordLimit = 10
)

// beliefSource is the run that a belief was learned from.
type beliefSource struct {
	EpisodeID string                  `json:"episodeId"`
	SessionID string                  `json:"sessionId,omitempty"`
	ProjectID string                  `json:"projectId,omitempty"`
	Agent     string                  `json:"agent,omitempty"`
	StartedAt time.Time               `json:"startedAt"`
	Outcome   string                  `json:"outcome,omitempty"`
	Note      string                  `json:"note,omitempty"`
	Polarity  belief.EvidencePolarity `json:"polarity,omitempty"`
}

// handleBeliefSources names the runs with these episode IDs.
func (a *app) handleBeliefSources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := a.debugBeliefTenantID(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ids := splitQueryCSV(r, "episode_id")
	out := make([]beliefSource, 0, len(ids))
	for _, id := range ids[:min(len(ids), beliefSourceLimit)] {
		if source, ok := a.beliefSource(r.Context(), tenantID, id); ok {
			out = append(out, source)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *app) beliefSource(ctx context.Context, tenantID int64, episodeID string) (beliefSource, bool) {
	if strings.TrimSpace(episodeID) == "" {
		return beliefSource{}, false
	}
	episode, ok, err := a.mgr.Belief.GetEpisode(ctx, tenantID, episodeID)
	if err != nil || !ok {
		return beliefSource{}, false
	}
	return beliefSource{
		EpisodeID: episode.ID,
		SessionID: episode.SessionID,
		ProjectID: episode.ProjectID,
		Agent:     episode.AgentRole,
		StartedAt: episode.StartedAt,
		Outcome:   episode.Outcome,
	}, true
}

// beliefSources lists the runs behind a belief, each once. The evidence of a
// reworded belief stays with its earlier wording, so those are followed too.
func (a *app) beliefSources(ctx context.Context, tenantID int64, item belief.Belief) []beliefSource {
	out := []beliefSource{}
	runs := map[string]bool{}
	wordings := map[string]bool{}
	for range beliefRewordLimit {
		wordings[item.ID] = true
		evidence, err := a.mgr.Belief.ListEvidence(ctx, belief.EvidenceQuery{TenantID: tenantID, BeliefID: item.ID, Limit: beliefSourceLimit})
		if err != nil {
			return out
		}
		for _, e := range evidence {
			if runs[e.EpisodeID] {
				continue
			}
			source, ok := a.beliefSource(ctx, tenantID, e.EpisodeID)
			if !ok {
				continue
			}
			runs[e.EpisodeID] = true
			source.Note, source.Polarity = e.Note, e.Polarity
			out = append(out, source)
		}
		earlier, _ := item.Metadata["supersedesBeliefId"].(string)
		if earlier == "" || wordings[earlier] {
			return out
		}
		previous, ok, err := a.mgr.Belief.GetBelief(ctx, tenantID, earlier)
		if err != nil || !ok {
			return out
		}
		item = previous
	}
	return out
}
