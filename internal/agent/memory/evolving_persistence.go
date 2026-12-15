package memory

import (
	"context"
	"sort"
	"strings"
	"time"

	"manifold/internal/observability"
)

func (em *EvolvingMemory) ExportMemories() []*MemoryEntry {
	em.mu.RLock()
	defer em.mu.RUnlock()
	return em.snapshotEntriesLocked()
}

// RebuildEmbeddings recomputes embeddings for existing memories using the
// current retrieval text recipe. It is intended for maintenance/backfill after
// changing embedding models or retrieval text composition.
func (em *EvolvingMemory) RebuildEmbeddings(ctx context.Context) error {
	if em == nil || !em.enableRAG {
		return nil
	}
	em.mu.RLock()
	entries := em.snapshotEntriesLocked()
	em.mu.RUnlock()
	if len(entries) == 0 {
		return nil
	}

	rebuilt := make(map[string][]float32, len(entries))
	for _, entry := range entries {
		if entry == nil || strings.TrimSpace(entry.ID) == "" {
			continue
		}
		text := retrievalTextForMemory(entry.Input, entry.Output, entry.Feedback, entry.Summary, entry.StrategyCard)
		vecs, err := em.embedFn(ctx, em.embedCfg, []string{text})
		if err != nil {
			return err
		}
		if len(vecs) == 0 {
			continue
		}
		rebuilt[entry.ID] = normalizeVector(vecs[0])
	}
	if len(rebuilt) == 0 {
		return nil
	}

	em.mu.Lock()
	for _, entry := range em.entries {
		if entry == nil {
			continue
		}
		vec, ok := rebuilt[entry.ID]
		if !ok {
			continue
		}
		entry.Embedding = vec
		if entry.Metadata == nil {
			entry.Metadata = make(map[string]any)
		}
		entry.Metadata["embedding_enabled"] = true
		entry.Metadata["embedding_text_basis"] = memoryEmbeddingTextBasis
		entry.Metadata["embedding_text_length"] = len(retrievalTextForMemory(entry.Input, entry.Output, entry.Feedback, entry.Summary, entry.StrategyCard))
		entry.Metadata["has_embedding"] = true
		delete(entry.Metadata, "embedding_error")
		em.markDirtyLocked(entry.ID)
	}
	entriesSnapshot := em.snapshotEntriesLocked()
	em.mu.Unlock()

	if em.store != nil {
		em.persistEntriesAsync(entriesSnapshot)
	}
	return nil
}

func (em *EvolvingMemory) startStoreJanitor(interval time.Duration) {
	store, ok := em.store.(EvolvingMemoryJanitorStore)
	if !ok || interval <= 0 {
		return
	}
	em.StartEpisode(context.Background(), func(ctx context.Context) {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}

			bgctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			removed, err := store.DeleteExpired(bgctx, time.Now().UTC())
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				observability.LoggerWithTrace(context.Background()).Error().Err(err).Msg("evolving_memory_expired_delete_failed")
				continue
			}
			if removed > 0 && em.metrics != nil {
				em.metrics.RecordPruned(context.Background(), "expired", int(removed))
			}
		}
	})
}

func filterExpiredEntries(entries []*MemoryEntry, now time.Time) []*MemoryEntry {
	if len(entries) == 0 {
		return entries
	}
	out := entries[:0]
	for _, entry := range entries {
		if entry == nil || (entry.ExpiresAt != nil && !entry.ExpiresAt.After(now)) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func (em *EvolvingMemory) snapshotEntriesLocked() []*MemoryEntry {
	return cloneEntrySlice(em.entries)
}

func (em *EvolvingMemory) persistEntriesAsync(entries []*MemoryEntry) {
	if em.store == nil {
		return
	}
	if _, ok := em.store.(EvolvingMemoryDeltaStore); ok {
		em.persistDirtyEntriesAsync()
		return
	}

	em.mu.Lock()
	em.pendingPersist = entries
	em.persistVersion++
	version := em.persistVersion
	delay := em.persistDelay
	uid := em.userID
	sid := em.sessionID
	em.mu.Unlock()

	em.writeAsync(delay, func() {
		em.mu.Lock()
		if em.persistVersion != version {
			em.mu.Unlock()
			return
		}
		entries := em.pendingPersist
		em.pendingPersist = nil
		em.mu.Unlock()

		bgctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := em.store.Save(bgctx, uid, sid, entries); err != nil {
			observability.LoggerWithTrace(bgctx).Error().Err(err).Msg("evolving_memory_persist_failed")
		}
	})
}

func (em *EvolvingMemory) persistDirtyEntriesAsync() {
	em.mu.Lock()
	if len(em.dirtyIDs) == 0 && len(em.deletedIDs) == 0 {
		em.mu.Unlock()
		return
	}
	em.persistVersion++
	version := em.persistVersion
	delay := em.persistDelay
	uid := em.userID
	sid := em.sessionID
	em.mu.Unlock()

	em.writeAsync(delay, func() {
		em.mu.Lock()
		if em.persistVersion != version {
			em.mu.Unlock()
			return
		}
		dirtyIDs := em.dirtyIDs
		deletedIDs := em.deletedIDs
		em.dirtyIDs = make(map[string]struct{})
		em.deletedIDs = make(map[string]struct{})
		entries := em.entriesForIDsLocked(dirtyIDs)
		idsToDelete := stringSetKeys(deletedIDs)
		em.mu.Unlock()

		deltaStore, ok := em.store.(EvolvingMemoryDeltaStore)
		if !ok {
			return
		}

		bgctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if len(entries) > 0 {
			if err := deltaStore.Upsert(bgctx, uid, sid, entries); err != nil {
				observability.LoggerWithTrace(bgctx).Error().Err(err).Msg("evolving_memory_delta_upsert_failed")
				em.requeueDelta(dirtyIDs, deletedIDs)
				return
			}
		}
		if len(idsToDelete) > 0 {
			if err := deltaStore.Delete(bgctx, uid, sid, idsToDelete); err != nil {
				observability.LoggerWithTrace(bgctx).Error().Err(err).Msg("evolving_memory_delta_delete_failed")
				em.requeueDelta(nil, deletedIDs)
			}
		}
	})
}

// requeueDelta returns IDs from a failed write to the pending sets so the next
// persist retries them. A change recorded since the attempt wins: an ID deleted
// meanwhile is not re-upserted, and one written again is not re-deleted.
func (em *EvolvingMemory) requeueDelta(dirtyIDs, deletedIDs map[string]struct{}) {
	em.mu.Lock()
	defer em.mu.Unlock()
	for id := range dirtyIDs {
		if _, deleted := em.deletedIDs[id]; !deleted {
			em.dirtyIDs[id] = struct{}{}
		}
	}
	for id := range deletedIDs {
		if _, dirty := em.dirtyIDs[id]; !dirty {
			em.deletedIDs[id] = struct{}{}
		}
	}
}

func (em *EvolvingMemory) touchAccessAsync(deltaStore EvolvingMemoryDeltaStore, ids []string, at time.Time) {
	if len(ids) == 0 {
		return
	}
	idsCopy := append([]string(nil), ids...)
	em.writeAsync(0, func() {
		bgctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := deltaStore.TouchAccess(bgctx, idsCopy, at); err != nil {
			observability.LoggerWithTrace(bgctx).Error().Err(err).Msg("evolving_memory_touch_access_failed")
		}
	})
}

func (em *EvolvingMemory) markDirtyLocked(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if em.dirtyIDs == nil {
		em.dirtyIDs = make(map[string]struct{})
	}
	em.dirtyIDs[id] = struct{}{}
	delete(em.deletedIDs, id)
}

func (em *EvolvingMemory) markDeletedLocked(ids []string) {
	if len(ids) == 0 {
		return
	}
	if em.deletedIDs == nil {
		em.deletedIDs = make(map[string]struct{})
	}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		delete(em.dirtyIDs, id)
		em.deletedIDs[id] = struct{}{}
	}
}

func (em *EvolvingMemory) entriesForIDsLocked(ids map[string]struct{}) []*MemoryEntry {
	if len(ids) == 0 {
		return nil
	}
	entries := make([]*MemoryEntry, 0, len(ids))
	for _, entry := range em.entries {
		if entry == nil {
			continue
		}
		if _, ok := ids[entry.ID]; ok {
			entries = append(entries, cloneEntry(entry))
		}
	}
	return entries
}

func stringSetKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
