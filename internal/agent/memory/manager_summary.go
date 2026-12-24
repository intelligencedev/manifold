package memory

import (
	"context"
	"strings"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
	"manifold/internal/persistence"
)

type summaryRequest struct {
	UserID          *int64
	Session         persistence.ChatSession
	Messages        []persistence.ChatMessage
	TargetCompactor llm.CompactionProvider
	TargetModel     string
	Policy          SummaryPolicy
}

func (m *Manager) ensureSummary(ctx context.Context, req summaryRequest) (string, int, *SummaryResult) {
	if !m.enabled || m.summary == nil {
		return req.Session.Summary, req.Session.SummarizedCount, nil
	}

	total := len(req.Messages)
	if total == 0 {
		return req.Session.Summary, req.Session.SummarizedCount, nil
	}

	plan := m.summaryPlan(req)
	if !plan.shouldSummarize() {
		return req.Session.Summary, req.Session.SummarizedCount, nil
	}
	summarizedCount := plan.cursor
	target := m.automaticSummaryTarget(req.Messages, plan)
	if target <= summarizedCount {
		return req.Session.Summary, req.Session.SummarizedCount, nil
	}

	chunk := req.Messages[summarizedCount:target]
	log := observability.LoggerWithTrace(ctx)
	logSummaryPlan(ctx, req, plan, len(chunk))
	result := summaryResult(plan, total, len(chunk))

	summaryCtx, cancel := AuxiliarySummaryContext(ctx, m.summaryCallTimeout)
	defer cancel()

	summary, err := m.summarizeChunk(summaryCtx, plan.summary, chunk, req.TargetCompactor, req.TargetModel, req.Policy)
	if err != nil {
		log.Error().Err(err).Str("session", req.Session.ID).Msg("chat_summary_failed")
		return req.Session.Summary, req.Session.SummarizedCount, result
	}

	if err := m.commitSummary(summaryCtx, req.UserID, req.Session, req.Messages, summary, target); err != nil {
		log.Error().Err(err).Str("session", req.Session.ID).Msg("chat_summary_persist_failed")
		return req.Session.Summary, req.Session.SummarizedCount, result
	}

	log.Info().Str("session", req.Session.ID).Int("messages", target).Msg("chat_summary_updated")
	result.Committed = true
	result.EstimatedTokensAfter = plan.overhead + estimatePersistedSummaryTokens(summary, req.TargetCompactor != nil, req.TargetModel) + estimateChatMessagesTokens(req.Messages[target:])
	log.Info().Str("session", req.Session.ID).Int("estimated_tokens_after", result.EstimatedTokensAfter).Int("tail_messages", total-target).Msg("chat_summary_context_after")
	return summary, target, result
}

type summaryPlan struct {
	summary           string
	contextSize       int
	plainContextSize  int
	reserveBuffer     int
	budget            int
	summaryTokens     int
	effectiveTokens   int
	unsummarizedCount int
	cursor            int
	overhead          int
	tailPercent       int
}

func (p summaryPlan) shouldSummarize() bool {
	return p.effectiveTokens > p.budget
}

func (m *Manager) summaryPlan(req summaryRequest) summaryPlan {
	cursor, summary := contextCheckpoint(req.Messages, req.Session.Summary, req.Session.SummarizedCount, req.TargetCompactor != nil, req.TargetModel)
	window := m.resolveTargetContextWindowTokens(req.Policy, req.TargetModel)
	reserve := budget.EffectiveReserve(window, m.reserveBufferTokens)
	summaryTokens := estimatePersistedSummaryTokens(summary, req.TargetCompactor != nil, req.TargetModel)
	if cursor == 0 {
		summaryTokens = 0
	}
	overhead := max(req.Policy.OverheadTokens, 0)
	if req.TargetCompactor != nil {
		overhead += llm.EstimateTokens(compactionContinuationRule)
	}
	plan := summaryPlan{
		summary:           summary,
		contextSize:       window,
		plainContextSize:  m.resolvePlainTextContextWindowTokens(req.Policy),
		reserveBuffer:     reserve,
		budget:            budget.UsableInput(window, reserve, req.Policy.InputTokenCeiling),
		summaryTokens:     summaryTokens,
		unsummarizedCount: len(req.Messages) - cursor,
		cursor:            cursor,
		overhead:          overhead,
		tailPercent:       req.Policy.PostCompactionPercent,
	}
	plan.effectiveTokens = overhead + summaryTokens + estimateChatMessagesTokens(req.Messages[cursor:])
	return plan
}

func estimateChatMessagesTokens(messages []persistence.ChatMessage) int {
	total := 0
	for _, msg := range messages {
		total += budget.EstimateMessageTokens(storedContextMessage(msg))
	}
	return total
}

func (m *Manager) automaticSummaryTarget(messages []persistence.ChatMessage, plan summaryPlan) int {
	remaining := budget.SummaryTailTokens(plan.budget, plan.overhead, max(plan.summaryTokens, min(m.maxSummaryChunkTokens, plan.budget/10)), plan.tailPercent)
	minTail := m.minKeepLastMessages
	cut := len(messages)
	for cut > plan.cursor {
		kept := len(messages) - cut
		tokens := budget.EstimateMessageTokens(storedContextMessage(messages[cut-1]))
		if kept >= minTail && (tokens > remaining || m.maxKeepLastMessages > 0 && kept >= m.maxKeepLastMessages) {
			break
		}
		cut--
		remaining -= tokens
	}
	for i := len(messages) - 1; i >= plan.cursor; i-- {
		if messages[i].Role == "user" {
			cut = min(cut, i)
			break
		}
	}
	return adjustIndexForToolDeps(messages, plan.cursor, cut)
}

// Keep absolute message indices for conditional summary commits. A reset
// supersedes earlier summaries even if a compaction finishes after the reset.
func contextCheckpoint(messages []persistence.ChatMessage, summary string, count int, native bool, model string) (int, string) {
	cursor := summaryCursor(summary, count, len(messages), native, model)
	if reset := contextStart(messages); reset > cursor {
		return reset, ""
	}
	return cursor, summaryAtCursor(summary, cursor)
}

func contextStart(messages []persistence.ChatMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "system" && strings.HasPrefix(messages[i].ID, persistence.ContextResetPrefix) {
			return i + 1
		}
	}
	return 0
}

func summaryCursor(summary string, count, total int, native bool, model string) int {
	if count <= 0 || count > total {
		return 0
	}
	ds := decodeDualSummary(summary)
	if ds.Plain == "" && (!native || !usableNativeSummary(ds.Compaction, model)) {
		return 0
	}
	return count
}

func estimatePersistedSummaryTokens(summary string, native bool, model string) int {
	ds := decodeDualSummary(summary)
	if native && usableNativeSummary(ds.Compaction, model) {
		item, _ := decodeCompactionSummary(ds.Compaction)
		return item.EstimatedTokens()
	}
	if ds.Plain == "" {
		return 0
	}
	return llm.EstimateTokens("Conversation summary (for context only):\n" + ds.Plain)
}

func usableNativeSummary(summary, model string) bool {
	item, ok := decodeCompactionSummary(summary)
	return ok && item.Model != "" && item.Model == model
}

func logSummaryPlan(ctx context.Context, req summaryRequest, plan summaryPlan, summarizingCount int) {
	observability.LoggerWithTrace(ctx).Info().
		Str("session", req.Session.ID).
		Int("messages", len(req.Messages)).
		Int("effective_tokens", plan.effectiveTokens).
		Int("summary_tokens", plan.summaryTokens).
		Int("unsummarized_count", plan.unsummarizedCount).
		Int("token_budget", plan.budget).
		Int("context_window", plan.contextSize).
		Int("request_overhead_tokens", plan.overhead).
		Int("plain_text_context_window", plan.plainContextSize).
		Int("reserve_buffer", plan.reserveBuffer).
		Int("summarizing_count", summarizingCount).
		Msg("summarization_triggered")
}

func summaryResult(plan summaryPlan, messageCount, summarizedCount int) *SummaryResult {
	return &SummaryResult{
		Triggered:           true,
		EstimatedTokens:     plan.effectiveTokens,
		TokenBudget:         plan.budget,
		ContextWindowTokens: plan.contextSize,
		ReserveBufferTokens: plan.reserveBuffer,
		MessageCount:        messageCount,
		SummarizedCount:     summarizedCount,
	}
}

func (m *Manager) resolveTargetContextWindowTokens(policy SummaryPolicy, targetModel string) int {
	ctxSize := policy.TargetContextWindowTokens
	if ctxSize <= 0 {
		ctxSize = m.contextWindowTokens
	}
	if ctxSize <= 0 && targetModel != "" {
		if size, _ := llm.ContextSize(targetModel); size > 0 {
			ctxSize = size
		}
	}
	if ctxSize <= 0 {
		ctxSize = 32_000
	}
	return ctxSize
}

func (m *Manager) resolvePlainTextContextWindowTokens(policy SummaryPolicy) int {
	ctxSize := policy.PlainTextContextWindowTokens
	if ctxSize <= 0 {
		ctxSize = m.plainTextContextWindowTokens
	}
	if ctxSize <= 0 && m.summaryModel != "" {
		if size, _ := llm.ContextSize(m.summaryModel); size > 0 {
			ctxSize = size
		}
	}
	if ctxSize <= 0 {
		ctxSize = 32_000
	}
	return ctxSize
}

func summaryAtCursor(summary string, cursor int) string {
	if cursor == 0 {
		return ""
	}
	return summary
}
