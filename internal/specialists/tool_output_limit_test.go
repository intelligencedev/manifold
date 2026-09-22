package specialists

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/tools"
)

func TestRegistrySetToolOutputTokenLimitPropagatesToAgents(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "k", Model: "m"}}
	r := NewRegistry(base, []config.SpecialistConfig{{Name: "s1"}}, http.DefaultClient, nil)
	r.SetToolOutputTokenLimit(25_000)

	a, ok := r.Get("s1")
	require.True(t, ok)
	assert.Equal(t, 25_000, a.ToolOutputTokenLimit)

	// Reloading specialists must keep the configured limit.
	r.ReplaceFromConfigs(base, []config.SpecialistConfig{{Name: "s2"}}, http.DefaultClient, nil)
	a, ok = r.Get("s2")
	require.True(t, ok)
	assert.Equal(t, 25_000, a.ToolOutputTokenLimit)
}

func TestAgentInferenceClipsToolOutputWithConfiguredLimit(t *testing.T) {
	t.Parallel()

	// 60k runes is above the default budget (10k tokens ≈ 40k runes).
	big := strings.Repeat("x", 60_000)
	tests := []struct {
		name     string
		tool     string
		limit    int
		wantClip bool
	}{
		{name: "default limit clips", tool: "run_cli", limit: 0, wantClip: true},
		{name: "raised limit keeps output", tool: "run_cli", limit: 50_000, wantClip: false},
		{name: "small limit clips", tool: "run_cli", limit: 1_000, wantClip: true},
		{name: "negative limit disables clip", tool: "run_cli", limit: -1, wantClip: false},
		{name: "file_read is exempt", tool: "file_read", limit: 1_000, wantClip: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reg := tools.NewRegistry()
			reg.Register(&staticOutputTool{name: tt.tool, output: big})
			provider := &recordToolResultProvider{tool: tt.tool}
			a := &Agent{
				Model:                "test-model",
				EnableTools:          true,
				ToolOutputTokenLimit: tt.limit,
				provider:             provider,
				tools:                reg,
			}

			_, err := a.Inference(context.Background(), "go", nil)
			require.NoError(t, err)
			clipped := strings.Contains(provider.toolResult, "truncated from the middle")
			assert.Equal(t, tt.wantClip, clipped, "tool result length %d", len(provider.toolResult))
		})
	}
}

type staticOutputTool struct {
	name   string
	output string
}

func (s *staticOutputTool) Name() string { return s.name }

func (s *staticOutputTool) JSONSchema() map[string]any {
	return map[string]any{"name": s.name, "description": "static", "parameters": map[string]any{"type": "object"}}
}

func (s *staticOutputTool) Call(context.Context, json.RawMessage) (any, error) {
	return s.output, nil
}

type recordToolResultProvider struct {
	tool       string
	calls      int
	toolResult string
}

func (p *recordToolResultProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	p.calls++
	if p.calls == 1 {
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: p.tool, Args: json.RawMessage(`{}`)}}}, nil
	}
	for _, m := range msgs {
		if m.Role == "tool" {
			p.toolResult = m.Content
		}
	}
	return llm.Message{Role: "assistant", Content: "done"}, nil
}

func (p *recordToolResultProvider) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return nil
}
