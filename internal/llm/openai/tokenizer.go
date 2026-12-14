package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	rs "github.com/openai/openai-go/v3/responses"

	"manifold/internal/llm"
	"manifold/internal/observability"
)

// ResponsesTokenizer implements llm.Tokenizer using the OpenAI Responses API
// /v1/responses/input_tokens preflight endpoint for accurate token counting.
type ResponsesTokenizer struct {
	client             *Client
	model              string
	cache              *llm.TokenCache
	scope              *llm.TokenScope
	toolOutputMaxChars int
}

// NewResponsesTokenizer creates a tokenizer that uses the Responses API input_tokens endpoint.
// The model parameter specifies which model to count tokens for (different models may tokenize differently).
func NewResponsesTokenizer(client *Client, model string, cache *llm.TokenCache, toolOutputMaxChars int) *ResponsesTokenizer {
	// toolOutputMaxChars <= 0 means no adapter-level clipping, matching what
	// responsesToolOutput sends for inference.
	return &ResponsesTokenizer{
		client: client,
		model:  model,
		cache:  cache, scope: new(llm.TokenScope),
		toolOutputMaxChars: toolOutputMaxChars,
	}
}

// CountTokens counts tokens for a single text string.
func (t *ResponsesTokenizer) CountTokens(ctx context.Context, text string) (int, error) {
	if strings.TrimSpace(text) == "" {
		return 0, nil
	}

	if t.cache != nil {
		if count, ok := t.cache.Get(t.scope, text); ok {
			return count, nil
		}
	}

	msgs := []llm.Message{{Role: "user", Content: text}}
	count, err := t.CountMessagesTokens(ctx, msgs)
	if err != nil {
		return 0, err
	}

	if t.cache != nil {
		t.cache.Set(t.scope, text, count)
	}

	return count, nil
}

// CountMessagesTokens counts tokens for a conversation (array of messages).
// This uses the /v1/responses/input_tokens endpoint for accurate counting.
func (t *ResponsesTokenizer) CountMessagesTokens(ctx context.Context, msgs []llm.Message) (int, error) {
	if len(msgs) == 0 {
		return 0, nil
	}
	if t == nil || t.client == nil {
		return llm.EstimateTokensForMessages(msgs), nil
	}
	if t.client.inputTokensUnsupported.Load() {
		return t.fallback(ctx, msgs)
	}

	log := observability.LoggerWithTrace(ctx)

	params := t.countParams(msgs)
	result, err := t.client.sdk.Responses.InputTokens.Count(ctx, params)
	if err != nil {
		var apiErr *sdk.Error
		if errors.As(err, &apiErr) {
			if apiErr.StatusCode == http.StatusNotFound {
				t.client.inputTokensUnsupported.Store(true)
				return t.fallback(ctx, msgs)
			}
			log.Warn().Int("status", apiErr.StatusCode).Msg("input_tokens_api_error")
			return 0, fmt.Errorf("input_tokens returned status %d", apiErr.StatusCode)
		}
		return 0, fmt.Errorf("input_tokens request: %w", err)
	}
	if result == nil || result.InputTokens <= 0 {
		return 0, fmt.Errorf("input_tokens returned an invalid count")
	}
	totalTokens := int(result.InputTokens)

	log.Debug().
		Int("total_tokens", totalTokens).
		Int("message_count", len(msgs)).
		Msg("input_tokens_counted")

	return totalTokens, nil
}

func (t *ResponsesTokenizer) countParams(msgs []llm.Message) rs.InputTokenCountParams {
	input, instructions := adaptResponsesInputWithLimit(msgs, t.toolOutputMaxChars)
	params := rs.InputTokenCountParams{
		Model: param.NewOpt(t.model),
	}
	if len(input) > 0 {
		params.Input.OfResponseInputItemArray = input
	}
	if strings.TrimSpace(instructions) != "" {
		params.Instructions = param.NewOpt(instructions)
	}
	return params
}

func (t *ResponsesTokenizer) fallback(ctx context.Context, msgs []llm.Message) (int, error) {
	if t.client.isSelfHosted() {
		return NewLocalTokenizer(t.client, t.model, nil).CountMessagesTokens(ctx, msgs)
	}
	return llm.EstimateTokensForMessages(msgs), nil
}

// Ensure ResponsesTokenizer implements llm.Tokenizer
var _ llm.Tokenizer = (*ResponsesTokenizer)(nil)
