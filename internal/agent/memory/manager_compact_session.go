package memory

import (
	"context"
	"fmt"
	"manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/persistence"
	"strings"
)

// CompactSession forces a conversation memory compaction pass for the session
// against the active target provider/model.
//
// When the target provider supports Responses API compaction, summarizeChunk
// runs native compaction and plain-text summary in parallel (the same path
// automatic summarization uses). Otherwise only the plain summary path runs
// through the configured summary model.
func (m *Manager) CompactSession(ctx context.Context, userID *int64, sessionID string, targetProvider llm.Provider, targetModel string, policy SummaryPolicy) (*CompactSessionResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("session id required")
	}
	if m == nil || !m.enabled || m.summary == nil {
		return nil, fmt.Errorf("chat memory summarization is unavailable")
	}

	session, err := m.contextSession(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	messages, err := m.listContextMessages(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}

	targetCompactor, compactionSupported := llm.ProviderCompactor(targetProvider)
	mode := "plain"
	if m.responsesCompactionEnabled(targetCompactor, targetModel) {
		mode = "native+plain"
	}

	plan := m.summaryPlan(summaryRequest{
		UserID:          userID,
		Session:         session,
		Messages:        messages,
		TargetCompactor: targetCompactor,
		TargetModel:     targetModel,
		Policy:          policy,
	})

	base := &CompactSessionResult{
		Mode:                    mode,
		CompactionSupported:     compactionSupported && m.responsesCompactionEnabled(targetCompactor, targetModel),
		MessageCount:            len(messages),
		PreviousSummarizedCount: session.SummarizedCount,
		SummarizedCount:         session.SummarizedCount,
		EstimatedTokens:         plan.effectiveTokens,
		TokenBudget:             plan.budget,
		ContextWindowTokens:     plan.contextSize,
		ReserveBufferTokens:     plan.reserveBuffer,
		SummaryPreview:          PlainTextSummary(session.Summary),
	}

	target, summarizedCount := len(messages), plan.cursor
	if target <= summarizedCount {
		base.Triggered = false
		base.NothingToCompact = true
		base.PreviousSummarizedCount = summarizedCount
		base.SummarizedCount = summarizedCount
		return base, nil
	}

	chunk := messages[summarizedCount:target]
	log := observability.LoggerWithTrace(ctx)
	log.Info().
		Str("session", sessionID).
		Int("messages", len(messages)).
		Int("summarizing_count", len(chunk)).
		Str("mode", mode).
		Msg("manual_compaction_triggered")

	summaryCtx, cancel := AuxiliarySummaryContext(ctx, m.summaryCallTimeout)
	defer cancel()

	summary, err := m.summarizeChunk(summaryCtx, summaryAtCursor(session.Summary, summarizedCount), chunk, targetCompactor, targetModel, policy)
	if err != nil {
		return nil, fmt.Errorf("compact session: %w", err)
	}
	if err := m.commitSummary(summaryCtx, userID, session, messages, summary, target); err != nil {
		return nil, fmt.Errorf("persist compact summary: %w", err)
	}

	base.Triggered = true
	if !usableNativeSummary(decodeDualSummary(summary).Compaction, targetModel) {
		base.Mode = "plain"
	}
	base.PreviousSummarizedCount = summarizedCount
	base.SummarizedCount = target
	base.SummaryPreview = PlainTextSummary(summary)
	log.Info().
		Str("session", sessionID).
		Int("summarized_count", target).
		Str("mode", mode).
		Msg("manual_compaction_completed")
	return base, nil
}

func (m *Manager) commitSummary(ctx context.Context, userID *int64, session persistence.ChatSession, messages []persistence.ChatMessage, summary string, target int) error {
	if store, ok := m.store.(persistence.ChatSummaryCommitter); ok {
		return store.CommitSummary(ctx, userID, session.ID, persistence.ChatSummaryCommit{
			PreviousSummary: session.Summary, PreviousCount: session.SummarizedCount,
			LastCoveredID: messages[target-1].ID, Summary: summary, Count: target,
		})
	}
	return m.store.UpdateSummary(ctx, userID, session.ID, summary, target)
}
