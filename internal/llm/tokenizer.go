package llm

import (
	"context"
	"encoding/json"
)

// Tokenizer provides accurate token counting for a specific provider.
type Tokenizer interface {
	// CountTokens returns the number of tokens in the given text.
	CountTokens(ctx context.Context, text string) (int, error)

	// CountMessagesTokens returns token count for a conversation.
	// This accounts for message formatting overhead (roles, separators, etc.)
	CountMessagesTokens(ctx context.Context, msgs []Message) (int, error)
}

// TokenizableProvider is an optional interface that providers can implement
// to offer accurate token counting.
type TokenizableProvider interface {
	Provider
	Tokenizer() Tokenizer
}

// EstimateTokens provides a heuristic fallback (chars/4) when accurate
// tokenization is unavailable.
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	// Simple heuristic: 4 characters per token on average.
	return len([]rune(s))/4 + 1
}

// EstimateTokensForMessages provides a rough token estimate for a slice
// of messages: their content plus any tool calls they carry.
func EstimateTokensForMessages(msgs []Message) int {
	total := 0
	for _, m := range msgs {
		total += EstimateTokens(m.Content) + EstimateNonTextTokens(m)
	}
	return total
}

// EstimateNonTextTokens counts the message components omitted when only
// role and content are sent to a text tokenizer. Tool schemas are per request.
func EstimateNonTextTokens(m Message) int {
	n := EstimateToolCallTokens(m.ToolCalls) + EstimateImageTokens(m.Images)
	if m.Compaction != nil {
		n += m.Compaction.EstimatedTokens()
	}
	return n
}

// EstimateToolCallTokens estimates the tool-call names and arguments an
// assistant message carries. Providers send them as part of the request, and
// arguments (for example a file body) can dwarf the message content.
func EstimateToolCallTokens(calls []ToolCall) int {
	total := 0
	for _, call := range calls {
		total += EstimateTokens(call.Name) + EstimateTokens(string(call.Args))
	}
	return total
}

// EstimateToolSchemaTokens estimates the tool definitions sent alongside the
// messages of a request.
func EstimateToolSchemaTokens(schemas []ToolSchema) int {
	total := 0
	for _, schema := range schemas {
		total += EstimateTokens(schema.Name) + EstimateTokens(schema.Description)
		if len(schema.Parameters) > 0 {
			params, _ := json.Marshal(schema.Parameters)
			total += EstimateTokens(string(params))
		}
	}
	return total
}
