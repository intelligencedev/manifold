package agents

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/tools"
)

type answeringProvider struct{ calls int }

func (p *answeringProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	p.calls++
	return llm.Message{Role: "assistant", Content: "default answer"}, nil
}

func (p *answeringProvider) ChatStream(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema, model string, h llm.StreamHandler) error {
	msg, err := p.Chat(ctx, msgs, schemas, model)
	h.OnDelta(msg.Content)
	return err
}

func TestAgentCallRefusesUnknownNames(t *testing.T) {
	t.Parallel()
	provider := &answeringProvider{}
	ctx := tools.WithProvider(t.Context(), provider)
	tool := NewAgentCallTool(tools.NewRegistry(), nil, nil)

	result, err := tool.Call(ctx, json.RawMessage(`{"agent_name":"missing","prompt":"go"}`))
	require.NoError(t, err)
	require.Equal(t, false, result.(map[string]any)["ok"])
	require.Contains(t, result.(map[string]any)["error"], `unknown agent "missing"`)
	require.Zero(t, provider.calls, "no model answers for an agent that does not exist")

	result, err = tool.Call(ctx, json.RawMessage(`{"prompt":"go"}`))
	require.NoError(t, err)
	require.Equal(t, true, result.(map[string]any)["ok"])
	require.Equal(t, "default answer", result.(map[string]any)["output"])
}
