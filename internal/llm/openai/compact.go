package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openai/openai-go/v3/packages/param"
	rs "github.com/openai/openai-go/v3/responses"

	"manifold/internal/llm"
	"manifold/internal/observability"
)

// Compact compresses conversation state using the Responses API compaction endpoint.
func (c *Client) Compact(ctx context.Context, msgs []llm.Message, model string, previous *llm.CompactionItem) (*llm.CompactionItem, error) {
	if c.api != "responses" {
		return nil, fmt.Errorf("responses api required for compaction")
	}
	effectiveModel := firstNonEmpty(model, c.model)
	log := observability.LoggerWithTrace(ctx)
	ctx, span := llm.StartRequestSpan(ctx, "OpenAI Responses Compact", effectiveModel, 0, len(msgs))
	defer span.End()
	llm.LogRedactedPrompt(ctx, msgs)

	input, instructions := buildCompactionInputWithLimit(msgs, previous, 0)
	req := rs.ResponseCompactParams{Model: rs.ResponseCompactParamsModel(effectiveModel)}
	if len(input) > 0 {
		req.Input.OfResponseInputItemArray = input
	}
	if strings.TrimSpace(instructions) != "" {
		req.Instructions = param.NewOpt(instructions)
	}
	applyResponseCompactExtraFields(&req, c.extra)

	start := time.Now()
	resp, err := c.sdk.Responses.Compact(ctx, req)
	if err != nil {
		log.Error().Err(err).Str("model", effectiveModel).Dur("duration", time.Since(start)).Msg("responses_compact_error")
		span.RecordError(err)
		return nil, err
	}

	var compacted llm.CompactionItem
	for _, item := range resp.Output {
		raw := json.RawMessage(item.RawJSON())
		if !json.Valid(raw) {
			return nil, errors.New("responses compact returned an invalid output item")
		}
		compacted.OutputItems = append(compacted.OutputItems, raw)
		if compacted.EncryptedContent == "" && item.Type == "compaction" {
			compacted.ID, compacted.EncryptedContent = item.ID, strings.TrimSpace(item.EncryptedContent)
		}
	}
	if compacted.EncryptedContent == "" {
		return nil, errors.New("responses compact returned no compaction item")
	}
	return &compacted, nil
}

func applyResponseCompactExtraFields(params *rs.ResponseCompactParams, extra map[string]any) {
	if params == nil || len(extra) == 0 {
		return
	}
	if v, ok := compactExtraString(extra, "prompt_cache_key", "promptCacheKey"); ok {
		params.PromptCacheKey = param.NewOpt(v)
	}
	if v, ok := compactExtraString(extra, "prompt_cache_retention", "promptCacheRetention"); ok {
		params.PromptCacheRetention = rs.ResponseCompactParamsPromptCacheRetention(v)
	}
	if v, ok := compactExtraString(extra, "service_tier", "serviceTier"); ok {
		params.ServiceTier = rs.ResponseCompactParamsServiceTier(v)
	}
}

func compactExtraString(extra map[string]any, keys ...string) (string, bool) {
	for _, key := range keys {
		raw, ok := extra[key]
		if !ok {
			continue
		}
		value := strings.TrimSpace(fmt.Sprint(raw))
		return value, value != ""
	}
	return "", false
}

func buildCompactionInputWithLimit(msgs []llm.Message, previous *llm.CompactionItem, toolOutputMaxChars int) ([]rs.ResponseInputItemUnionParam, string) {
	items := make([]rs.ResponseInputItemUnionParam, 0, len(msgs)+1)
	if previous != nil && strings.TrimSpace(previous.EncryptedContent) != "" {
		items = appendResponseCompaction(items, *previous)
	}

	toolCallIDs, toolOutputIDs := compactionToolIDs(msgs)
	var sys []string
	state := compactionInputState{
		items:         items,
		toolCallIDs:   toolCallIDs,
		toolOutputIDs: toolOutputIDs,
	}
	for _, m := range msgs {
		switch m.Role {
		case "system":
			if strings.TrimSpace(m.Content) != "" {
				sys = append(sys, m.Content)
			}
		case "user":
			state.appendUserMessage(m)
		case "assistant":
			state.appendAssistantMessage(m)
		case "tool":
			state.appendToolMessage(m, toolOutputMaxChars)
		}
	}

	return state.items, strings.Join(sys, "\n\n")
}

type compactionInputState struct {
	items          []rs.ResponseInputItemUnionParam
	toolCallIDs    map[string]string
	toolOutputIDs  map[string]struct{}
	assistantIndex int
}

func compactionToolIDs(msgs []llm.Message) (map[string]string, map[string]struct{}) {
	toolCallIDs := llm.ToolCallNames(msgs)
	toolOutputIDs := make(map[string]struct{}, 8)
	for _, m := range msgs {
		if m.Role == "tool" {
			addCompactionToolOutputID(toolOutputIDs, m)
		}
	}
	return toolCallIDs, toolOutputIDs
}

func addCompactionToolOutputID(ids map[string]struct{}, msg llm.Message) {
	toolID := strings.TrimSpace(msg.ToolID)
	if toolID != "" {
		ids[toolID] = struct{}{}
	}
}

func (s *compactionInputState) appendUserMessage(msg llm.Message) {
	content := strings.TrimSpace(msg.Content)
	if content == "" {
		content = " "
	}
	part := rs.ResponseInputContentParamOfInputText(content)
	s.items = append(s.items, rs.ResponseInputItemUnionParam{OfInputMessage: &rs.ResponseInputItemMessageParam{
		Content: rs.ResponseInputMessageContentListParam{part},
		Role:    "user",
	}})
}

func (s *compactionInputState) appendAssistantMessage(msg llm.Message) {
	s.appendAssistantToolCalls(msg)
	content := strings.TrimSpace(msg.Content)
	if content == "" {
		return
	}
	s.assistantIndex++
	msgID := fmt.Sprintf("msg_%d", s.assistantIndex)
	text := rs.ResponseOutputTextParam{Text: content, Annotations: []rs.ResponseOutputTextAnnotationUnionParam{}}
	contentParts := []rs.ResponseOutputMessageContentUnionParam{{OfOutputText: &text}}
	s.items = append(s.items, rs.ResponseInputItemParamOfOutputMessage(contentParts, msgID, rs.ResponseOutputMessageStatusCompleted))
}

func (s *compactionInputState) appendAssistantToolCalls(msg llm.Message) {
	for _, tc := range msg.ToolCalls {
		callID := strings.TrimSpace(tc.ID)
		if callID == "" {
			continue
		}
		if _, ok := s.toolOutputIDs[callID]; !ok {
			continue
		}
		s.items = append(s.items, rs.ResponseInputItemParamOfFunctionCall(string(tc.Args), callID, tc.Name))
	}
}

func (s *compactionInputState) appendToolMessage(msg llm.Message, toolOutputMaxChars int) {
	toolID := strings.TrimSpace(msg.ToolID)
	if toolID == "" {
		return
	}
	toolName, ok := s.toolCallIDs[toolID]
	if !ok {
		return
	}
	out := responsesToolOutput(msg.Content, toolName, toolOutputMaxChars)
	s.items = append(s.items, rs.ResponseInputItemParamOfFunctionCallOutput(toolID, out))
}
