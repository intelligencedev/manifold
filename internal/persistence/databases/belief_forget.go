package databases

import (
	"context"
	"slices"

	"manifold/internal/agent/memory/belief"
)

// ListEpisodesByEvolvingEntry returns the runs recorded for the named memories.
func (s *memBeliefStore) ListEpisodesByEvolvingEntry(_ context.Context, tenantID int64, entryIDs []string) ([]belief.Episode, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []belief.Episode
	for _, episode := range s.episodes {
		if episode.TenantID == normalizeTenantID(tenantID) && slices.Contains(entryIDs, episode.EvolvingEntryID) {
			out = append(out, cloneBeliefEpisode(episode))
		}
	}
	return out, nil
}

// DeleteEvidence removes the named evidence records.
func (s *memBeliefStore) DeleteEvidence(_ context.Context, tenantID int64, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if evidence, ok := s.evidence[id]; ok && evidence.TenantID == normalizeTenantID(tenantID) {
			delete(s.evidence, id)
		}
	}
	return nil
}

// ListEpisodesByEvolvingEntry returns the runs recorded for the named memories.
func (s *sqliteBeliefStore) ListEpisodesByEvolvingEntry(ctx context.Context, tenantID int64, entryIDs []string) ([]belief.Episode, error) {
	if err := s.Init(ctx); err != nil || len(entryIDs) == 0 {
		return nil, err
	}
	inSQL, args := sqliteStringInClause(entryIDs)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, tenant_id, scope_id, project_id, objective_id, session_id, agent_role, user_id,
	started_at, ended_at, outcome, outcome_signal, evolving_entry_id, metadata
FROM belief_episodes
WHERE tenant_id = ? AND evolving_entry_id IN (`+inSQL+`)`, append([]any{normalizeTenantID(tenantID)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []belief.Episode
	for rows.Next() {
		episode, err := scanBeliefEpisode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, episode)
	}
	return out, rows.Err()
}

// DeleteEvidence removes the named evidence records.
func (s *sqliteBeliefStore) DeleteEvidence(ctx context.Context, tenantID int64, ids []string) error {
	if err := s.Init(ctx); err != nil || len(ids) == 0 {
		return err
	}
	inSQL, args := sqliteStringInClause(ids)
	_, err := s.db.ExecContext(ctx, `DELETE FROM belief_evidence WHERE tenant_id = ? AND id IN (`+inSQL+`)`,
		append([]any{normalizeTenantID(tenantID)}, args...)...)
	return err
}
