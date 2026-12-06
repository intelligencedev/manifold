package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
	"manifold/internal/persistence"
	"strings"
)

func (m *Manager) compactChunk(ctx context.Context, compactor llm.CompactionProvider, targetModel string, existing dualSummary, chunk []persistence.ChatMessage, policy SummaryPolicy) (string, error) {
	var prev *llm.CompactionItem
	msgs := make([]llm.Message, 0, len(chunk)+1)
	if usableNativeSummary(existing.Compaction, targetModel) {
		item, _ := decodeCompactionSummary(existing.Compaction)
		prev = &item
	} else if strings.TrimSpace(existing.Plain) != "" {
		msgs = append(msgs, llm.Message{Role: "assistant", Content: existing.Plain})
	}
	for _, msg := range chunk {
		msgs = append(msgs, storedContextMessage(msg))
	}

	window := m.resolveTargetContextWindowTokens(policy, targetModel)
	inputTokens := estimateMessagesTokens(msgs)
	inputLimit := budget.UsableInput(window, m.reserveBufferTokens, policy.InputTokenCeiling)
	if prev != nil {
		inputTokens += prev.EstimatedTokens()
	}
	if inputTokens > inputLimit {
		return "", fmt.Errorf("native compaction input exceeds target budget (%d tokens)", inputTokens)
	}
	if !completeCompactionToolExchanges(msgs) {
		return "", fmt.Errorf("native compaction input contains incomplete tool exchanges")
	}

	item, err := compactor.Compact(ctx, msgs, targetModel, prev)
	if err != nil {
		if isCompactionEndpointUnavailable(err) {
			m.compactionUnavailable.Store(targetModel, true)
			observability.LoggerWithTrace(ctx).Warn().Str("model", targetModel).Msg("responses_compaction_disabled")
		}
		return "", err
	}
	if item == nil || strings.TrimSpace(item.EncryptedContent) == "" {
		return "", fmt.Errorf("responses compaction returned empty content")
	}
	if item.EstimatedTokens() > inputLimit {
		return "", fmt.Errorf("native continuation exceeds target budget")
	}
	next := *item
	next.Model = targetModel
	encoded := encodeCompactionSummary(next)
	if encoded == "" {
		return "", fmt.Errorf("responses compaction encode failed")
	}
	return encoded, nil
}

func completeCompactionToolExchanges(msgs []llm.Message) bool {
	calls := make(map[string]struct{})
	for _, msg := range msgs {
		for _, call := range msg.ToolCalls {
			if call.ID == "" {
				return false
			}
			calls[call.ID] = struct{}{}
		}
		if msg.Role == "tool" {
			if _, ok := calls[msg.ToolID]; !ok {
				return false
			}
			delete(calls, msg.ToolID)
		}
	}
	return len(calls) == 0
}

func isCompactionEndpointUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "404") ||
		strings.Contains(msg, "not found") ||
		strings.Contains(msg, "not_found") ||
		strings.Contains(msg, "responses api required for compaction")
}

func decodeCompactionSummary(summary string) (llm.CompactionItem, bool) {
	trimmed := strings.TrimSpace(summary)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return llm.CompactionItem{}, false
	}
	var payload struct {
		Type string `json:"type"`
		llm.CompactionItem
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return llm.CompactionItem{}, false
	}
	if payload.Type != compactionSummaryType || strings.TrimSpace(payload.EncryptedContent) == "" {
		return llm.CompactionItem{}, false
	}
	return payload.CompactionItem, true
}

func encodeCompactionSummary(item llm.CompactionItem) string {
	payload := struct {
		Type string `json:"type"`
		llm.CompactionItem
	}{Type: compactionSummaryType, CompactionItem: item}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(raw)
}
