package memory

import (
	"context"
	"fmt"
	"manifold/internal/embedding"
	"manifold/internal/observability"
	"math"
	"sort"
	"time"
)

// relevanceBasedPrune drops entries that have decayed below the floor, then the
// least relevant ones until the session fits. Survivors keep their order, which
// the recent window relies on. The caller holds em.mu.
func (em *EvolvingMemory) relevanceBasedPrune(ctx context.Context) {
	log := observability.LoggerWithTrace(ctx)

	now := time.Now()
	remove := make(map[*MemoryEntry]bool)
	var candidates []*MemoryEntry
	for _, e := range em.entries {
		if em.isProtectedByQualityFloor(e) {
			continue
		}
		e.RelevanceScore = em.computeRelevanceScore(now, e)
		if e.RelevanceScore < em.minRelevance {
			remove[e] = true
		} else {
			candidates = append(candidates, e)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].RelevanceScore < candidates[j].RelevanceScore
	})
	excess := len(em.entries) - len(remove) - em.maxSize
	for _, e := range candidates[:max(0, min(excess, len(candidates)))] {
		remove[e] = true
	}
	if len(remove) == 0 {
		return
	}

	kept := make([]*MemoryEntry, 0, len(em.entries)-len(remove))
	removedIDs := make([]string, 0, len(remove))
	removedEntries := make([]*MemoryEntry, 0, len(remove))
	for _, e := range em.entries {
		if !remove[e] {
			kept = append(kept, e)
			continue
		}
		removedIDs = append(removedIDs, e.ID)
		removedEntries = append(removedEntries, cloneEntry(e))
	}
	em.entries = kept
	em.archivePruned(ctx, removedEntries, "relevance")
	em.markDeletedLocked(removedIDs)

	log.Info().
		Int("removed_count", len(removedIDs)).
		Int("remaining", len(em.entries)).
		Msg("evolving_memory_relevance_pruned")
	if em.metrics != nil {
		em.metrics.RecordPruned(ctx, "relevance", len(removedIDs))
	}
}

func (em *EvolvingMemory) archivePruned(ctx context.Context, entries []*MemoryEntry, reason string) {
	if em == nil || len(entries) == 0 || em.store == nil {
		return
	}
	archive, ok := em.store.(EvolvingMemoryArchiveStore)
	if !ok {
		return
	}
	if err := archive.Archive(ctx, em.userID, em.sessionID, entries, reason); err != nil {
		observability.LoggerWithTrace(ctx).Warn().Err(err).Str("reason", reason).Msg("evolving_memory_archive_failed")
	}
}

func (em *EvolvingMemory) isProtectedByQualityFloor(entry *MemoryEntry) bool {
	if entry == nil || em.pruneQualityFloor <= 0 || entry.AccessCount < em.pruneQualityFloor {
		return false
	}
	f := entry.StructuredFeedback
	if f == nil || f.UserObservation == userDisputed {
		return false
	}
	return f.UserObservation == userConfirmed || !isUnverifiedCompletion(f) && f.Type == FeedbackSuccess
}

func (em *EvolvingMemory) computeRelevanceScore(now time.Time, entry *MemoryEntry) float64 {
	if entry == nil {
		return 0
	}

	referenceTime := entry.LastAccessedAt
	if referenceTime.IsZero() {
		referenceTime = entry.CreatedAt
	}
	if referenceTime.IsZero() {
		referenceTime = now
	}

	daysSinceAccess := now.Sub(referenceTime).Hours() / 24
	if daysSinceAccess < 0 {
		daysSinceAccess = 0
	}

	decayFactor := math.Pow(em.relevanceDecay, daysSinceAccess)
	accessBoost := 1.0 + 0.1*math.Log1p(float64(entry.AccessCount))
	return decayFactor * accessBoost
}

func normalizeRankingWeights(weights RankingWeights) RankingWeights {
	if weights.DecayHalfLifeDays <= 0 {
		weights.DecayHalfLifeDays = 30
	}
	if weights.SuccessWeight <= 0 {
		weights.SuccessWeight = 1.2
	}
	if weights.FailureWeight <= 0 {
		weights.FailureWeight = 0.6
	}
	if weights.PartialWeight <= 0 {
		weights.PartialWeight = 0.9
	}
	if weights.AccessCountWeight <= 0 {
		weights.AccessCountWeight = 0.1
	}
	return weights
}

func (em *EvolvingMemory) embedQuery(ctx context.Context, query string) ([]float32, embedding.InstructionResult, error) {
	instruction := embedding.FormatQueryInput(em.embedCfg, embedding.UseCaseEvolvingMemoryQuery, query, "")
	cacheKey := instruction.Input
	now := time.Now()
	em.queryCacheMu.Lock()
	if cached, ok := em.queryCache[cacheKey]; ok && now.Before(cached.expiresAt) {
		cached.lastUsed = now
		em.queryCache[cacheKey] = cached
		vec := append([]float32(nil), cached.vec...)
		em.queryCacheMu.Unlock()
		return vec, instruction, nil
	}
	em.queryCacheMu.Unlock()

	vecs, err := em.embedFn(ctx, em.embedCfg, []string{instruction.Input})
	if err != nil {
		return nil, instruction, err
	}
	if len(vecs) == 0 {
		return nil, instruction, fmt.Errorf("empty query embedding")
	}
	vec := normalizeVector(vecs[0])
	em.storeQueryEmbedding(cacheKey, vec, now)
	return vec, instruction, nil
}

func (em *EvolvingMemory) storeQueryEmbedding(query string, vec []float32, now time.Time) {
	if em.queryCacheMax <= 0 || em.queryCacheTTL <= 0 {
		return
	}
	em.queryCacheMu.Lock()
	defer em.queryCacheMu.Unlock()

	if len(em.queryCache) >= em.queryCacheMax {
		var oldestKey string
		var oldest time.Time
		for key, cached := range em.queryCache {
			if oldestKey == "" || cached.lastUsed.Before(oldest) {
				oldestKey = key
				oldest = cached.lastUsed
			}
		}
		delete(em.queryCache, oldestKey)
	}

	em.queryCache[query] = embeddingCacheEntry{
		vec:       append([]float32(nil), vec...),
		expiresAt: now.Add(em.queryCacheTTL),
		lastUsed:  now,
	}
}

func (em *EvolvingMemory) compositeScore(sim float64, entry *MemoryEntry, now time.Time) float64 {
	return em.scoreComponents(sim, entry, now).Composite
}

func (em *EvolvingMemory) scoreComponents(sim float64, entry *MemoryEntry, now time.Time) MemoryScoreExplanation {
	weights := em.rankingWeights
	referenceTime := entry.LastAccessedAt
	if referenceTime.IsZero() {
		referenceTime = entry.CreatedAt
	}
	if referenceTime.IsZero() {
		referenceTime = now
	}
	ageDays := now.Sub(referenceTime).Hours() / 24
	if ageDays < 0 {
		ageDays = 0
	}
	decay := math.Pow(0.5, ageDays/weights.DecayHalfLifeDays)
	accessBoost := 1 + weights.AccessCountWeight*math.Log1p(float64(entry.AccessCount))
	quality := qualityWeight(entry.StructuredFeedback, weights)
	composite := sim * decay * quality * accessBoost
	return MemoryScoreExplanation{
		Entry:         entry,
		Similarity:    sim,
		Decay:         decay,
		QualityWeight: quality,
		AccessBoost:   accessBoost,
		Composite:     composite,
		FinalScore:    composite,
	}
}

func isUnverifiedCompletion(f *StructuredFeedback) bool {
	return f != nil && (f.Type == "completed_unverified" || f.Message == "Task completed successfully")
}

func qualityWeight(feedback *StructuredFeedback, weights RankingWeights) float64 {
	if feedback == nil {
		return 1
	}
	switch {
	case feedback.UserObservation == userConfirmed:
		return weights.SuccessWeight
	case feedback.UserObservation == userDisputed:
		return weights.FailureWeight
	case isUnverifiedCompletion(feedback):
		return 1
	}
	switch feedback.Type {
	case FeedbackSuccess:
		return weights.SuccessWeight
	case FeedbackFailure:
		return weights.FailureWeight
	case FeedbackPartial, FeedbackInProgress:
		return weights.PartialWeight
	default:
		return 1
	}
}
