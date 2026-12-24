package memory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/persistence"

	"github.com/rs/zerolog"
)

func (m *Manager) BuildContextForProvider(ctx context.Context, userID *int64, sessionID string, targetProvider llm.Provider, targetModel string, policy SummaryPolicy) ([]llm.Message, *SummaryResult, error) {
	log := observability.LoggerWithTrace(ctx)
	if sessionID == "" {
		return nil, nil, nil
	}
	targetCompactor, targetSupportsCompaction := llm.ProviderCompactor(targetProvider)
	session, err := m.contextSession(ctx, userID, sessionID)
	if err != nil {
		return nil, nil, err
	}
	messages, err := m.listContextMessages(ctx, userID, sessionID)
	if err != nil {
		return nil, nil, err
	}
	log.Info().Str("session_id", sessionID).Int("messages_count", len(messages)).Msg("build_context_list_messages")
	summary, summarizedCount, summaryResult := m.contextSummary(ctx, contextSummaryRequest{
		userID:          userID,
		session:         session,
		messages:        messages,
		targetCompactor: targetCompactor,
		targetModel:     targetModel,
		policy:          policy,
	})
	total := len(messages)
	tailStart, summary := contextCheckpoint(messages, summary, summarizedCount, targetSupportsCompaction, targetModel)
	tailStart = adjustedContextTailStart(log, sessionID, messages, summarizedCount, tailStart)
	history := make([]llm.Message, 0, (total-tailStart)+1)
	if targetSupportsCompaction {
		history = append(history, llm.Message{Role: "system", Content: compactionContinuationRule})
	}
	history = appendContextSummary(history, summaryAtCursor(summary, tailStart), targetSupportsCompaction, targetModel)
	history = appendStoredContextMessages(log, history, messages[tailStart:])
	return history, summaryResult, nil
}

func (m *Manager) listContextMessages(ctx context.Context, userID *int64, sessionID string) ([]persistence.ChatMessage, error) {
	messages, err := m.store.ListMessages(ctx, userID, sessionID, 0)
	if errors.Is(err, persistence.ErrNotFound) {
		return nil, nil
	}
	return messages, err
}

func (m *Manager) contextSession(ctx context.Context, userID *int64, sessionID string) (persistence.ChatSession, error) {
	session, err := m.store.GetSession(ctx, userID, sessionID)
	if errors.Is(err, persistence.ErrNotFound) {
		return persistence.ChatSession{ID: sessionID}, nil
	}
	return session, err
}

type contextSummaryRequest struct {
	userID          *int64
	session         persistence.ChatSession
	messages        []persistence.ChatMessage
	targetCompactor llm.CompactionProvider
	targetModel     string
	policy          SummaryPolicy
}

func (m *Manager) contextSummary(ctx context.Context, req contextSummaryRequest) (string, int, *SummaryResult) {
	summary := req.session.Summary
	summarizedCount := req.session.SummarizedCount
	if !m.enabled {
		return summary, summarizedCount, nil
	}
	updatedSummary, updatedCount, result := m.ensureSummary(ctx, summaryRequest{
		UserID:          req.userID,
		Session:         req.session,
		Messages:        req.messages,
		TargetCompactor: req.targetCompactor,
		TargetModel:     req.targetModel,
		Policy:          req.policy,
	})
	if updatedSummary != "" || updatedCount != summarizedCount {
		summary = updatedSummary
		summarizedCount = updatedCount
	}
	return summary, summarizedCount, result
}

func adjustedContextTailStart(log interface {
	Warn() *zerolog.Event
}, sessionID string, messages []persistence.ChatMessage, summarizedCount, tailStart int) int {
	adjusted := adjustIndexForToolDeps(messages, contextStart(messages), tailStart)
	if adjusted >= tailStart {
		return tailStart
	}
	if adjusted < max(summarizedCount, 0) {
		log.Warn().
			Str("session_id", sessionID).
			Int("summarized_count", summarizedCount).
			Int("tail_start", tailStart).
			Int("adjusted_tail_start", adjusted).
			Msg("tail_start_crosses_tool_chain_including_pre_summarized_tool_calls")
	}
	return adjusted
}

func appendContextSummary(history []llm.Message, summary string, native bool, model string) []llm.Message {
	ds := decodeDualSummary(summary)
	if native {
		if item, ok := decodeCompactionSummary(ds.Compaction); ok && item.Model != "" && item.Model == model {
			return append(history, llm.Message{Role: "assistant", Compaction: &item})
		}
	}
	if ds.Plain != "" {
		return appendPlainSummary(history, ds.Plain)
	}
	return history
}

func appendPlainSummary(history []llm.Message, plain string) []llm.Message {
	return append(history, llm.Message{
		Role:    "system",
		Content: "Conversation summary (for context only):\n" + plain,
	})
}

func appendStoredContextMessages(log interface {
	Debug() *zerolog.Event
}, history []llm.Message, messages []persistence.ChatMessage) []llm.Message {
	for i, msg := range messages {
		log.Debug().Int("index", i).Str("role", msg.Role).Int("content_len", len(msg.Content)).Str("content_preview", truncate(msg.Content, 100)).Msg("build_context_message")
		turn := storedContextMessage(msg)
		turn.StoredMessageID = msg.ID
		history = append(history, turn)
	}
	return history
}

func storedContextMessage(msg persistence.ChatMessage) llm.Message {
	if decoded, ok := decodeAssistantContextMessage(msg); ok {
		return decoded
	}
	if decoded, ok := decodeToolContextMessage(msg); ok {
		return decoded
	}
	return llm.Message{Role: msg.Role, Content: msg.Content, ToolID: msg.ToolID}
}

func decodeAssistantContextMessage(msg persistence.ChatMessage) (llm.Message, bool) {
	if msg.Role != "assistant" || !strings.HasPrefix(strings.TrimSpace(msg.Content), "{") {
		return llm.Message{}, false
	}
	var data struct {
		Content   string         `json:"content"`
		ToolCalls []llm.ToolCall `json:"tool_calls"`
	}
	if err := json.Unmarshal([]byte(msg.Content), &data); err != nil || len(data.ToolCalls) == 0 {
		return llm.Message{}, false
	}
	return llm.Message{Role: msg.Role, Content: data.Content, ToolCalls: data.ToolCalls}, true
}

func decodeToolContextMessage(msg persistence.ChatMessage) (llm.Message, bool) {
	if msg.Role != "tool" || !strings.HasPrefix(strings.TrimSpace(msg.Content), "{") {
		return llm.Message{}, false
	}
	var data struct {
		Content string `json:"content"`
		ToolID  string `json:"tool_id"`
	}
	if err := json.Unmarshal([]byte(msg.Content), &data); err != nil || data.ToolID == "" {
		return llm.Message{}, false
	}
	return llm.Message{Role: msg.Role, Content: data.Content, ToolID: data.ToolID}, true
}

// adjustIndexForToolDeps ensures that if the kept tail includes any tool response
// messages, it also includes the preceding assistant message(s) that contain the
// corresponding ToolCalls.
//
// This prevents provider-specific request validation failures (e.g., Anthropic
// requires tool_result to reference a prior tool_use) and avoids losing metadata
// chains required by some providers (e.g., Gemini thought signatures).
//
