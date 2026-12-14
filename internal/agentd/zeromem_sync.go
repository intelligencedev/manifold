package agentd

import (
	"context"
	"sort"
	"strings"

	"manifold/internal/agent/memory/zeromem"
	persist "manifold/internal/persistence"

	"github.com/rs/zerolog/log"
)

func (s *zeroMemService) indexFor(userID int64) *zeromem.Index {
	s.mu.Lock()
	if ix, ok := s.indexes[userID]; ok {
		s.mu.Unlock()
		return ix
	}
	snapshots := s.snapshots
	s.mu.Unlock()

	// Build and restore outside s.mu: reading and decoding a snapshot is disk
	// I/O, and holding the service-wide lock across it stalled every other
	// user's Zero-Mem lane. Concurrent first requests for the same user may
	// both build an index; the first one stored wins.
	cfg := zeromem.DefaultConfig()
	cfg.Semantic = s.semanticCfg
	ix := zeromem.NewIndex(cfg, s.embedder, nil)
	ix.SetSemanticSelector(s.selector)
	if profiler, ok := s.selector.(zeromem.SemanticProfiler); ok {
		ix.SetSemanticProfiler(profiler)
	}
	if verifier, ok := s.selector.(zeromem.AnswerVerifier); ok {
		ix.SetAnswerVerifier(verifier)
	}
	var sourceVersions map[string]string
	if snapshots != nil {
		if snapshot, found, err := snapshots.Load(userID, s.embedder.ID()); err != nil {
			log.Warn().Err(err).Int64("user", userID).Msg("zeromem_snapshot_load_failed")
		} else if found {
			if err := ix.Restore(snapshot); err != nil {
				log.Warn().Err(err).Int64("user", userID).Msg("zeromem_snapshot_restore_failed")
			} else {
				sourceVersions = snapshot.SourceVersions
				log.Info().Int64("user", userID).Int("turns", ix.Stats().Turns).Msg("zeromem_snapshot_restored")
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.indexes[userID]; ok {
		return existing
	}
	s.indexes[userID] = ix
	if sourceVersions != nil {
		if s.transitVers == nil {
			s.transitVers = map[int64]map[string]string{}
		}
		s.transitVers[userID] = cloneTransitVersions(sourceVersions)
	}
	return ix
}

// The shared sync may outlive its triggering request, but never the stores.
// Admission and shutdown share mu so Add cannot race a zero-count Wait.
func (s *zeroMemService) admitWorkerLocked() (context.Context, bool) {
	if s.closed {
		return nil, false
	}
	if s.lifetime == nil {
		s.lifetime, s.cancel = context.WithCancel(context.Background())
	}
	s.workers.Add(1)
	return s.lifetime, true
}

func (s *zeroMemService) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.workers.Wait()
}

// syncAsync ingests chat messages not yet indexed. One sync per user runs at a
// time; the index deduplicates by message id so overlapping passes are safe.
// The returned channel closes when the in-flight (or newly started) sync pass
// finishes.
func (s *zeroMemService) syncAsync(userID int64) <-chan struct{} {
	s.mu.Lock()
	if s.syncDone == nil {
		s.syncDone = map[int64]chan struct{}{}
	}
	if s.syncErr == nil {
		s.syncErr = map[int64]bool{}
	}
	if s.syncSkipped == nil {
		s.syncSkipped = map[int64]int{}
	}
	if ch, ok := s.syncDone[userID]; ok {
		s.mu.Unlock()
		return ch
	}
	ch := make(chan struct{})
	parent, ok := s.admitWorkerLocked()
	if !ok {
		s.mu.Unlock()
		close(ch)
		return ch
	}
	s.syncDone[userID] = ch
	s.mu.Unlock()

	go func() {
		defer s.workers.Done()
		defer func() {
			s.mu.Lock()
			delete(s.syncDone, userID)
			s.mu.Unlock()
			close(ch)
		}()
		ctx, cancel := context.WithTimeout(parent, zeroMemSyncTimeout)
		defer cancel()
		report, err := s.syncUserWithReport(ctx, userID)
		if snapshotStore := s.snapshotStore(); snapshotStore != nil && err == nil && ctx.Err() == nil {
			snapshot := s.indexFor(userID).Snapshot()
			snapshot.SourceVersions = s.transitVersions(userID)
			if saveErr := snapshotStore.Save(userID, snapshot); saveErr != nil {
				log.Warn().Err(saveErr).Int64("user", userID).Msg("zeromem_snapshot_save_failed")
			} else {
				log.Info().Int64("user", userID).Msg("zeromem_snapshot_saved")
			}
		}
		s.mu.Lock()
		s.syncErr[userID] = err != nil
		s.syncSkipped[userID] = report.skippedTurns
		s.mu.Unlock()
		indexedTurns := s.indexFor(userID).Stats().Turns
		if err != nil {
			log.Warn().
				Err(err).
				Int64("user", userID).
				Int("processed_turns", report.processedTurns).
				Int("skipped_turns", report.skippedTurns).
				Int("indexed_turns", indexedTurns).
				Msg("zeromem_sync_failed")
		} else if report.skippedTurns > 0 {
			log.Warn().
				Err(report.firstSkipErr).
				Int64("user", userID).
				Int("processed_turns", report.processedTurns).
				Int("skipped_turns", report.skippedTurns).
				Int("indexed_turns", indexedTurns).
				Msg("zeromem_sync_completed_with_skips")
		} else {
			log.Info().
				Int64("user", userID).
				Int("processed_turns", report.processedTurns).
				Int("skipped_turns", 0).
				Int("indexed_turns", indexedTurns).
				Msg("zeromem_sync_completed")
		}
	}()
	return ch
}

func (s *zeroMemService) syncUser(ctx context.Context, userID int64) error {
	_, err := s.syncUserWithReport(ctx, userID)
	return err
}

func (s *zeroMemService) syncUserWithReport(ctx context.Context, userID int64) (zeroMemSyncReport, error) {
	var report zeroMemSyncReport
	ix := s.indexFor(userID)
	// Transit is already durable, bounded, and commonly contains the facts a
	// new session asks about. Refresh it before walking the potentially large
	// transcript so a cold start can answer from durable memory while Chat is
	// still being indexed in the same background pass.
	if err := s.syncTransit(ctx, userID, ix, &report); err != nil {
		return report, err
	}
	// Match the persistence scoping used at write time: rows carry a NULL
	// user id when auth is disabled, so a scoped query would match nothing.
	var scopedUser *int64
	if s.authEnabled {
		scopedUser = &userID
	}
	chatTurnIDs := map[string]bool{}
	sessions, err := s.chat.ListSessionsByKind(ctx, scopedUser, persist.ChatSessionKindChat)
	if err != nil {
		return report, err
	}
	// Ingest chronologically so windows, episodes, and session order reflect
	// the true interaction timeline.
	sort.Slice(sessions, func(a, b int) bool {
		if sessions[a].CreatedAt.Equal(sessions[b].CreatedAt) {
			return sessions[a].ID < sessions[b].ID
		}
		return sessions[a].CreatedAt.Before(sessions[b].CreatedAt)
	})
	for _, sess := range sessions {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if !ownsHistory(scopedUser, sess.UserID) {
			continue
		}
		msgs, err := s.chat.ListMessages(ctx, scopedUser, sess.ID, 0)
		if err != nil {
			return report, err
		}
		sort.SliceStable(msgs, func(a, b int) bool {
			return msgs[a].CreatedAt.Before(msgs[b].CreatedAt)
		})
		for _, msg := range msgs {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			turn, ok := chatIndexTurn(sess.ID, msg)
			if !ok {
				continue
			}
			chatTurnIDs[turn.ID] = true
			if err := ix.IngestProjectTurn(ctx, turn.ID, turn.SessionID, turn.ProjectID, turn.Speaker, turn.Text, turn.TS); err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return report, ctxErr
				}
				report.skippedTurns++
				if report.firstSkipErr == nil {
					report.firstSkipErr = err
				}
				continue
			}
			report.processedTurns++
		}
	}
	staleChatTurnIDs := make(map[string]bool)
	for _, turn := range ix.Turns() {
		if isChatSpeaker(turn.Speaker) && turn.ID != "" && !chatTurnIDs[turn.ID] {
			staleChatTurnIDs[turn.ID] = true
		}
	}
	if removed := ix.RemoveTurnIDs(staleChatTurnIDs); removed > 0 {
		log.Info().Int64("user", userID).Int("removed_turns", removed).Msg("zeromem_chat_index_reconciled")
	}
	return report, nil
}

// A nil query owner requests historical desktop data. Some legacy stores
// return every row for that query, including records owned by accounts.
func ownsHistory(want, got *int64) bool {
	if want == nil {
		return got == nil || *got == 0
	}
	return got != nil && *got == *want
}

func chatIndexTurn(session string, msg persist.ChatMessage) (zeromem.Turn, bool) {
	text := strings.TrimSpace(msg.Content)
	if text == "" || session == "" || strings.TrimSpace(msg.ID) == "" || (msg.SessionID != "" && msg.SessionID != session) {
		return zeromem.Turn{}, false
	}
	switch msg.Role {
	case "user", "assistant", "tool":
		return zeromem.Turn{ID: msg.ID, SessionID: session, ProjectID: msg.ProjectID, Speaker: msg.Role, Text: text, TS: msg.CreatedAt.Unix()}, true
	default:
		return zeromem.Turn{}, false
	}
}

func isChatSpeaker(speaker string) bool {
	switch strings.ToLower(strings.TrimSpace(speaker)) {
	case "user", "assistant", "tool":
		return true
	default:
		return false
	}
}

func (s *zeroMemService) snapshotStore() *zeroMemSnapshotStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshots
}
