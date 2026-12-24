package memory

import (
	"context"
	"fmt"
	"manifold/internal/observability"
	"slices"
	"time"

	"github.com/google/uuid"
)

type MemoryEditOp struct {
	Type       string   `json:"type"`        // PRUNE, MERGE, UPDATE_TAG
	IDs        []string `json:"ids"`         // entry IDs to operate on
	NewSummary string   `json:"new_summary"` // for MERGE
	Tag        string   `json:"tag"`         // for UPDATE_TAG
	Reason     string   `json:"reason"`      // short rationale for audit/debugging
}

// ApplyEdits applies memory editing operations (for ReMem REFINE phase). Edits
// are model-authored, so they reach the user's ordinary lessons in any chat of
// the current project but never verified evidence.
func (em *EvolvingMemory) ApplyEdits(ctx context.Context, ops []MemoryEditOp) error {
	log := observability.LoggerWithTrace(ctx)
	for _, op := range ops {
		switch op.Type {
		case "PRUNE", "MERGE", "UPDATE_TAG":
		default:
			log.Warn().Str("type", op.Type).Msg("evolving_memory_unknown_edit_op")
			continue
		}
		applied, err := em.applyEdit(ctx, op)
		if err != nil {
			log.Error().Err(err).Str("type", op.Type).Msg("evolving_memory_edit_failed")
			return err
		}
		if !applied {
			log.Info().Str("type", op.Type).Strs("ids", op.IDs).Msg("evolving_memory_edit_refused")
			continue
		}
		log.Info().Str("type", op.Type).Strs("ids", op.IDs).Msg("evolving_memory_edited")
	}
	return nil
}

func (em *EvolvingMemory) applyEdit(ctx context.Context, op MemoryEditOp) (bool, error) {
	// Embed a merged lesson before taking the write lock.
	var merged *MemoryEntry
	if op.Type == "MERGE" {
		found, ok, err := em.editable(ctx, op.IDs)
		if !ok || err != nil {
			return false, err
		}
		merged = em.mergedEntry(ctx, found, op.NewSummary)
	}

	em.workers.writeMu.Lock()
	defer em.workers.writeMu.Unlock()
	found, ok, err := em.editable(ctx, op.IDs)
	if !ok || err != nil {
		return false, err
	}
	switch op.Type {
	case "PRUNE":
		em.archiveFound(ctx, found, "model_edit")
		return true, em.removeLocked(ctx, found)
	case "MERGE":
		// Keep the replacement before removing what it replaces.
		if deltaStore, ok := em.store.(EvolvingMemoryDeltaStore); ok {
			if err := deltaStore.Upsert(ctx, em.userID, em.sessionID, []*MemoryEntry{merged}); err != nil {
				return false, err
			}
		}
		em.archiveFound(ctx, found, "model_edit")
		if err := em.removeLocked(ctx, found); err != nil {
			return false, err
		}
		em.mu.Lock()
		em.entries = append(em.entries, merged)
		em.markDirtyLocked(merged.ID)
		snapshot := em.snapshotEntriesLocked()
		em.mu.Unlock()
		em.persistEntriesAsync(snapshot)
		return true, nil
	default:
		return true, em.tagLocked(ctx, found, op.Tag)
	}
}

// editable returns the named entries if the model may change all of them.
func (em *EvolvingMemory) editable(ctx context.Context, ids []string) ([]StoredMemory, bool, error) {
	found, err := em.locate(ctx, ids)
	if err != nil || len(found) == 0 || len(found) != len(uniqueIDs(ids)) {
		return nil, false, err
	}
	for _, item := range found {
		if !automaticallyEditable(item.Entry) || item.Entry.SourceProject() != MemoryProject(ctx) {
			return nil, false, nil
		}
	}
	return found, true, nil
}

// automaticallyEditable excludes verified evidence and anything the user has
// given feedback on. Model edits and duplicate merging share this rule.
func automaticallyEditable(e *MemoryEntry) bool {
	if e == nil || e.Scope != "" && e.Scope != MemoryScopeSession {
		return false
	}
	f := e.StructuredFeedback
	return f == nil || len(f.Checks) == 0 && f.UserObservation == ""
}

// Delete removes the user's memories from any chat. It is the user's own action,
// so none of the limits on model-authored edits apply. It reports how many
// entries it removed.
func (em *EvolvingMemory) Delete(ctx context.Context, ids []string) (int, error) {
	em.workers.writeMu.Lock()
	defer em.workers.writeMu.Unlock()
	found, err := em.locate(ctx, ids)
	if err != nil || len(found) == 0 {
		return 0, err
	}
	// A merged entry stands for every run folded into it.
	var all []string
	for _, item := range found {
		all = append(all, item.Entry.ID)
		all = append(all, mergedFrom(item.Entry)...)
	}
	// Do this first: if it fails, the entry stays listed and can be deleted again.
	if em.config != nil && em.config.Derived != nil {
		if err := em.config.Derived.ForgetDerived(ctx, em.userID, all); err != nil {
			return 0, fmt.Errorf("remove what was learned from the memory: %w", err)
		}
	}
	if userStore, ok := em.store.(EvolvingMemoryUserStore); ok {
		if err := userStore.PurgeArchived(ctx, em.userID, all); err != nil {
			return 0, err
		}
	}
	if err := em.removeLocked(ctx, found); err != nil {
		return 0, err
	}
	return len(found), nil
}

// locate finds the user's entries in live caches, which may be ahead of the
// store, and then in the store.
func (em *EvolvingMemory) locate(ctx context.Context, ids []string) ([]StoredMemory, error) {
	wanted := uniqueIDs(ids)
	var found []StoredMemory
	for _, session := range em.workers.userSessions(em.userID) {
		session.mu.RLock()
		for _, e := range session.entries {
			if e != nil && wanted[e.ID] {
				found = append(found, StoredMemory{SessionID: session.sessionID, Entry: cloneEntry(e)})
				delete(wanted, e.ID)
			}
		}
		session.mu.RUnlock()
	}
	userStore, ok := em.store.(EvolvingMemoryUserStore)
	if !ok || len(wanted) == 0 {
		return found, nil
	}
	missing := make([]string, 0, len(wanted))
	for id := range wanted {
		missing = append(missing, id)
	}
	stored, err := userStore.FindForUser(ctx, em.userID, missing)
	if err != nil {
		return nil, err
	}
	return append(found, stored...), nil
}

// removeLocked deletes entries from the graph mirror, the store and every live
// cache. The caller holds the write lock. A failure leaves the entry listed, so
// the removal can be retried.
func (em *EvolvingMemory) removeLocked(ctx context.Context, found []StoredMemory) error {
	ids := make([]string, 0, len(found))
	bySession := map[string][]string{}
	for _, item := range found {
		if forgetter, ok := em.magmaSink.(EvolvingMemoryForgetter); ok {
			if err := forgetter.ForgetEvolvingMemory(ctx, em.userID, item.SessionID, item.Entry); err != nil {
				return fmt.Errorf("remove memory graph copy: %w", err)
			}
		}
		ids = append(ids, item.Entry.ID)
		bySession[item.SessionID] = append(bySession[item.SessionID], item.Entry.ID)
	}
	if deltaStore, ok := em.store.(EvolvingMemoryDeltaStore); ok {
		for sessionID, sessionIDs := range bySession {
			if err := deltaStore.Delete(ctx, em.userID, sessionID, sessionIDs); err != nil {
				return err
			}
		}
	}
	gone := uniqueIDs(ids)
	for _, session := range em.workers.userSessions(em.userID) {
		session.mu.Lock()
		before := len(session.entries)
		session.entries = slices.DeleteFunc(session.entries, func(e *MemoryEntry) bool { return e != nil && gone[e.ID] })
		for id := range gone {
			delete(session.dirtyIDs, id)
		}
		changed := len(session.entries) != before
		snapshot := session.snapshotEntriesLocked()
		session.mu.Unlock()
		// Stores without row deletes are rewritten from the cache.
		if _, ok := session.store.(EvolvingMemoryDeltaStore); !ok && changed && session.store != nil {
			session.persistEntriesAsync(snapshot)
		}
	}
	return nil
}

// tagLocked sets a metadata tag on entries. The caller holds the write lock.
func (em *EvolvingMemory) tagLocked(ctx context.Context, found []StoredMemory, tag string) error {
	setTag := func(e *MemoryEntry) {
		if e.Metadata == nil {
			e.Metadata = make(map[string]any)
		}
		e.Metadata["tag"] = tag
	}
	deltaStore, isDelta := em.store.(EvolvingMemoryDeltaStore)
	ids := map[string]bool{}
	for _, item := range found {
		ids[item.Entry.ID] = true
		setTag(item.Entry)
		if isDelta {
			if err := deltaStore.Upsert(ctx, em.userID, item.SessionID, []*MemoryEntry{item.Entry}); err != nil {
				return err
			}
		}
	}
	for _, session := range em.workers.userSessions(em.userID) {
		session.mu.Lock()
		changed := false
		for _, e := range session.entries {
			if ids[e.ID] {
				setTag(e)
				changed = true
			}
		}
		snapshot := session.snapshotEntriesLocked()
		session.mu.Unlock()
		if !isDelta && changed && session.store != nil {
			session.persistEntriesAsync(snapshot)
		}
	}
	return nil
}

// archiveFound keeps a copy of what a model edit or a merge removes.
func (em *EvolvingMemory) archiveFound(ctx context.Context, found []StoredMemory, reason string) {
	archive, ok := em.store.(EvolvingMemoryArchiveStore)
	if !ok {
		return
	}
	for _, item := range found {
		if err := archive.Archive(ctx, em.userID, item.SessionID, []*MemoryEntry{item.Entry}, reason); err != nil {
			observability.LoggerWithTrace(ctx).Warn().Err(err).Msg("evolving_memory_archive_failed")
		}
	}
}

func uniqueIDs(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// mergedFrom lists the entries folded into e, as written or as reloaded.
func mergedFrom(e *MemoryEntry) []string {
	switch ids := e.Metadata["merged_from"].(type) {
	case []string:
		return ids
	case []any:
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if text, ok := id.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

// mergedEntry combines multiple entries into one with a new summary.
func (em *EvolvingMemory) mergedEntry(ctx context.Context, found []StoredMemory, newSummary string) *MemoryEntry {
	toMerge := make([]*MemoryEntry, 0, len(found))
	var sources []string
	for _, item := range found {
		toMerge = append(toMerge, item.Entry)
		sources = append(sources, item.Entry.ID)
		sources = append(sources, mergedFrom(item.Entry)...)
	}
	newSummary = limitUTF8Bytes(redactPII(newSummary), maxStoredOutputBytes)
	representative := selectRepresentativeEntry(toMerge)
	structuredFeedback := bestStructuredFeedback(toMerge)
	feedback := "merged"
	if structuredFeedback != nil && structuredFeedback.Type != "" {
		feedback = string(structuredFeedback.Type)
	}

	merged := &MemoryEntry{
		ID:                 uuid.New().String(),
		Input:              representative.Input,
		Output:             representative.Output,
		Feedback:           feedback,
		Summary:            newSummary,
		RawTrace:           longestRawTrace(toMerge),
		MemoryType:         mergedMemoryType(toMerge),
		StrategyCard:       mergeStrategyCards(toMerge),
		Scope:              mergedMemoryScope(toMerge),
		StructuredFeedback: structuredFeedback,
		AccessCount:        mergedAccessCount(toMerge),
		LastAccessedAt:     latestAccessedAt(toMerge),
		RelevanceScore:     bestRelevanceScore(toMerge),
		Metadata: map[string]any{
			"merged_from": sources,
		},
		CreatedAt: time.Now(),
	}

	if merged.Metadata == nil {
		merged.Metadata = make(map[string]any)
	}
	merged.Metadata["embedding_enabled"] = em.enableRAG
	merged.Metadata["embedding_text_basis"] = memoryEmbeddingTextBasis
	if em.enableRAG {
		retrievalText := retrievalTextForMemory(merged.Input, merged.Output, merged.Feedback, merged.Summary, merged.StrategyCard)
		merged.Metadata["embedding_text_length"] = len(retrievalText)
		vecs, err := em.embedFn(ctx, em.embedCfg, []string{retrievalText})
		if err != nil {
			observability.LoggerWithTrace(ctx).Warn().Err(err).Msg("evolving_memory_merge_embed_failed_storing_without_embedding")
			merged.Metadata["embedding_error"] = err.Error()
		} else if len(vecs) > 0 {
			merged.Embedding = normalizeVector(vecs[0])
		}
	}
	merged.Metadata["has_embedding"] = len(merged.Embedding) > 0

	return merged
}

func mergedMemoryScope(entries []*MemoryEntry) MemoryScope {
	for _, entry := range entries {
		if entry != nil && entry.Scope == MemoryScopeUser {
			return MemoryScopeUser
		}
	}
	return MemoryScopeSession
}

func selectRepresentativeEntry(entries []*MemoryEntry) *MemoryEntry {
	if len(entries) == 0 {
		return &MemoryEntry{}
	}
	representative := entries[0]
	bestRank := feedbackRank(representative.StructuredFeedback)
	for _, entry := range entries[1:] {
		rank := feedbackRank(entry.StructuredFeedback)
		if rank > bestRank || rank == bestRank && len(entry.Output) > len(representative.Output) {
			representative = entry
			bestRank = rank
		}
	}
	return representative
}

func bestStructuredFeedback(entries []*MemoryEntry) *StructuredFeedback {
	var best *StructuredFeedback
	bestRank := -1
	for _, entry := range entries {
		if entry == nil || entry.StructuredFeedback == nil {
			continue
		}
		rank := feedbackRank(entry.StructuredFeedback)
		if rank > bestRank {
			copyFeedback := *entry.StructuredFeedback
			best = &copyFeedback
			bestRank = rank
		}
	}
	return best
}

func feedbackRank(feedback *StructuredFeedback) int {
	if feedback == nil {
		return 0
	}
	switch feedback.Type {
	case FeedbackSuccess:
		return 4
	case FeedbackPartial, FeedbackInProgress:
		return 3
	case FeedbackFailure:
		return 1
	default:
		return 2
	}
}

func longestRawTrace(entries []*MemoryEntry) string {
	var longest string
	for _, entry := range entries {
		if entry != nil && len(entry.RawTrace) > len(longest) {
			longest = entry.RawTrace
		}
	}
	return longest
}

func mergeStrategyCards(entries []*MemoryEntry) string {
	parts := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry != nil && entry.StrategyCard != "" {
			parts = append(parts, entry.StrategyCard)
		}
	}
	return mergeSummaryText(parts)
}

func mergedMemoryType(entries []*MemoryEntry) MemoryType {
	foundFactual := false
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		switch entry.MemoryType {
		case MemoryProcedural:
			return MemoryProcedural
		case MemoryFactual:
			foundFactual = true
		}
	}
	if foundFactual {
		return MemoryFactual
	}
	return MemoryEpisodic
}

func mergedAccessCount(entries []*MemoryEntry) int {
	total := 0
	for _, entry := range entries {
		if entry != nil {
			total += entry.AccessCount
		}
	}
	return total
}

func latestAccessedAt(entries []*MemoryEntry) time.Time {
	var latest time.Time
	for _, entry := range entries {
		if entry != nil && entry.LastAccessedAt.After(latest) {
			latest = entry.LastAccessedAt
		}
	}
	return latest
}

func bestRelevanceScore(entries []*MemoryEntry) float64 {
	best := 0.0
	for _, entry := range entries {
		if entry != nil && entry.RelevanceScore > best {
			best = entry.RelevanceScore
		}
	}
	return best
}
