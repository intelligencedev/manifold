package memory

import (
	"context"
	"fmt"
	"manifold/internal/llm"
	"manifold/internal/observability"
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

	messages, err := m.listContextMessages(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	session, err := m.contextSession(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}

	targetCompactor, compactionSupported := llm.ProviderCompactor(targetProvider)
	mode := "plain"
	if m.responsesCompactionEnabled(targetCompactor) {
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
		CompactionSupported:     compactionSupported && m.responsesCompactionEnabled(targetCompactor),
		MessageCount:            len(messages),
		PreviousSummarizedCount: session.SummarizedCount,
		SummarizedCount:         session.SummarizedCount,
		EstimatedTokens:         plan.effectiveTokens,
		TokenBudget:             plan.budget,
		ContextWindowTokens:     plan.contextSize,
		ReserveBufferTokens:     plan.reserveBuffer,
		SummaryPreview:          PlainTextSummary(session.Summary),
	}

	chunk, target, summarizedCount, ok := summaryChunk(messages, session.SummarizedCount)
	if !ok {
		base.Triggered = false
		base.NothingToCompact = true
		base.PreviousSummarizedCount = summarizedCount
		base.SummarizedCount = summarizedCount
		return base, nil
	}

	log := observability.LoggerWithTrace(ctx)
	log.Info().
		Str("session", sessionID).
		Int("messages", len(messages)).
		Int("summarizing_count", len(chunk)).
		Str("mode", mode).
		Msg("manual_compaction_triggered")

	summaryCtx, cancel := AuxiliarySummaryContext(ctx, m.summaryCallTimeout)
	defer cancel()

	summary, err := m.summarizeChunk(summaryCtx, session.Summary, chunk, targetCompactor, targetModel)
	if err != nil {
		return nil, fmt.Errorf("compact session: %w", err)
	}
	if err := m.store.UpdateSummary(summaryCtx, userID, sessionID, summary, target); err != nil {
		return nil, fmt.Errorf("persist compact summary: %w", err)
	}

	base.Triggered = true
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
