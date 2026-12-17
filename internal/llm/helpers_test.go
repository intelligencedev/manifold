package llm

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPopIntExtraParam(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		in        map[string]any
		keys      []string
		value     int64
		found, ok bool
		left      []string
	}{
		{"int", map[string]any{"max_tokens": 64, "seed": 1}, []string{"maxTokens"}, 64, true, true, []string{"seed"}},
		{"string number", map[string]any{"Max-Tokens": " 128 "}, []string{"max_tokens"}, 128, true, true, nil},
		{"float string truncates", map[string]any{"top_k": "7.9"}, []string{"topK"}, 7, true, true, nil},
		{"json number", map[string]any{"top_k": json.Number("12")}, []string{"top_k"}, 12, true, true, nil},
		{"float64", map[string]any{"top_k": 3.0}, []string{"top_k"}, 3, true, true, nil},
		{"not a number is still removed", map[string]any{"max_tokens": "lots"}, []string{"max_tokens"}, 0, true, false, nil},
		{"absent", map[string]any{"seed": 1}, []string{"max_tokens"}, 0, false, false, []string{"seed"}},
		{"blank key ignored", map[string]any{"": 5}, []string{" "}, 0, false, false, []string{""}},
		{"no keys", map[string]any{"max_tokens": 1}, nil, 0, false, false, []string{"max_tokens"}},
		{"empty map", map[string]any{}, []string{"max_tokens"}, 0, false, false, nil},
	}
	for _, tc := range tests {
		value, found, ok := PopIntExtraParam(tc.in, tc.keys...)
		assert.Equal(t, tc.value, value, tc.name)
		assert.Equal(t, tc.found, found, tc.name)
		assert.Equal(t, tc.ok, ok, tc.name)
		left := []string{}
		for k := range tc.in {
			left = append(left, k)
		}
		assert.ElementsMatch(t, tc.left, left, tc.name)
	}
	assert.NotPanics(t, func() { PopIntExtraParam(nil, "max_tokens") })
}

func TestResolveContextWindow(t *testing.T) {
	t.Parallel()
	const unknown = "synthetic-b06-model-without-a-known-window"
	known, ok := ContextSize("gpt-5")
	if !ok {
		t.Skip("gpt-5 window overridden in this environment")
	}
	assert.Equal(t, known, ResolveContextWindow("gpt-5", 0), "known model uses its capacity")
	assert.Equal(t, 1000, ResolveContextWindow("gpt-5", 1000), "a smaller configured window wins")
	assert.Equal(t, known, ResolveContextWindow("gpt-5", known*4), "configured cannot exceed capacity")
	assert.Equal(t, 9000, ResolveContextWindow(unknown, 9000), "unknown model trusts configuration")
	assert.Equal(t, 32_000, ResolveContextWindow(unknown, 0), "unknown and unconfigured uses the floor")
	assert.Equal(t, 32_000, ResolveContextWindow("", -5))
}

func TestEstimateToolSchemaTokens(t *testing.T) {
	t.Parallel()
	assert.Zero(t, EstimateToolSchemaTokens(nil))
	bare := []ToolSchema{{Name: "read"}}
	withParams := []ToolSchema{{Name: "read", Description: "Read a file from the project", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}}
	assert.Equal(t, EstimateTokens("read"), EstimateToolSchemaTokens(bare))
	assert.Greater(t, EstimateToolSchemaTokens(withParams), EstimateToolSchemaTokens(bare))
	two := append(withParams, withParams...)
	assert.Equal(t, 2*EstimateToolSchemaTokens(withParams), EstimateToolSchemaTokens(two), "per-schema costs add up")
}

func TestMediaPromptContext(t *testing.T) {
	t.Parallel()
	_, ok := ImagePromptFromContext(t.Context())
	assert.False(t, ok)
	opts, ok := ImagePromptFromContext(WithImagePrompt(t.Context(), ImagePromptOptions{Size: "1K"}))
	assert.True(t, ok)
	assert.Equal(t, "1K", opts.Size)
	_, ok = ImagePromptFromContext(nil) //nolint:staticcheck // nil is part of the contract
	assert.False(t, ok)
	_, ok = ImagePromptFromContext(WithImagePrompt(nil, ImagePromptOptions{})) //nolint:staticcheck // nil is part of the contract
	assert.True(t, ok)

	_, ok = VideoPromptFromContext(t.Context())
	assert.False(t, ok)
	_, ok = VideoPromptFromContext(WithVideoPrompt(t.Context(), VideoPromptOptions{}))
	assert.True(t, ok)
	_, ok = VideoPromptFromContext(WithVideoPrompt(nil, VideoPromptOptions{})) //nolint:staticcheck // nil is part of the contract
	assert.True(t, ok)
	_, ok = VideoPromptFromContext(nil) //nolint:staticcheck // nil is part of the contract
	assert.False(t, ok)
	// Image and video requests do not leak into each other.
	_, ok = VideoPromptFromContext(WithImagePrompt(context.Background(), ImagePromptOptions{}))
	assert.False(t, ok)
}
