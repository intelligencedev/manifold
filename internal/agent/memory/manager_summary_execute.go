package memory

import (
	"context"
	"fmt"
	"strings"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
	"manifold/internal/persistence"
)

func (m *Manager) summarizeChunk(ctx context.Context, existingSummary string, chunk []persistence.ChatMessage, targetCompactor llm.CompactionProvider, targetModel string, policy SummaryPolicy) (string, error) {
	if m.summary == nil {
		return existingSummary, fmt.Errorf("llm provider unavailable")
	}

	existing := decodeDualSummary(existingSummary)
	plain, err := m.plainSummarize(ctx, existing.Plain, chunk, policy)
	if err != nil {
		return existingSummary, err
	}
	if !m.responsesCompactionEnabled(targetCompactor, targetModel) {
		return plain, nil
	}

	native, err := m.compactChunk(ctx, targetCompactor, targetModel, existing, chunk, policy)
	if err != nil {
		observability.LoggerWithTrace(ctx).Warn().Err(err).Msg("native_compaction_using_plain_summary")
		return plain, nil
	}
	return encodeDualSummary(dualSummary{Compaction: native, Plain: plain}), nil
}

func (m *Manager) responsesCompactionEnabled(targetCompactor llm.CompactionProvider, targetModel string) bool {
	_, unavailable := m.compactionUnavailable.Load(targetModel)
	return targetCompactor != nil && !unavailable
}

func (m *Manager) plainSummarize(ctx context.Context, existing string, chunk []persistence.ChatMessage, policy SummaryPolicy) (string, error) {
	sections := m.buildPlainSummarySections(existing, chunk)
	window := m.resolvePlainTextContextWindowTokens(policy)
	limit := window - budget.EffectiveReserve(window, m.reserveBufferTokens)
	return ReduceSummary(ctx, sections, m.maxSummaryChunkTokens, limit, m.summaryInstructions.Snapshot(),
		m.countSummaryPromptTokens,
		func(ctx context.Context, msgs []llm.Message) (string, error) {
			resp, err := m.summary.Chat(ctx, msgs, nil, m.summaryModel)
			return resp.Content, err
		})
}

func (m *Manager) buildPlainSummarySections(existing string, chunk []persistence.ChatMessage) []string {
	sections := make([]string, 0, len(chunk)+1)
	if strings.TrimSpace(existing) != "" {
		sections = append(sections, "Existing summary:\n"+existing)
	}
	for _, msg := range chunk {
		sections = append(sections, SummarySection(storedContextMessage(msg)))
	}
	return sections
}

func estimateMessagesTokens(msgs []llm.Message) int {
	return budget.EstimateTokens(msgs)
}

func (m *Manager) countSummaryPromptTokens(ctx context.Context, msgs []llm.Message) int {
	if m.summaryTokenizer != nil {
		if tokens, err := m.summaryTokenizer.CountMessagesTokens(ctx, msgs); err == nil && tokens > 0 {
			return tokens
		}
	}
	return estimateMessagesTokens(msgs)
}
