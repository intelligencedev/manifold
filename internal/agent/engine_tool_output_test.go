package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/tools"
)

type blobTool struct {
	name string
	blob string
}

func (t *blobTool) Name() string               { return t.name }
func (t *blobTool) JSONSchema() map[string]any { return map[string]any{"type": "object"} }
func (t *blobTool) Call(context.Context, json.RawMessage) (any, error) {
	return map[string]any{"content": t.blob}, nil
}

func newToolOutputEngine(t *testing.T, limit int, tl ...tools.Tool) *Engine {
	t.Helper()
	reg := tools.NewRegistry()
	for _, tool := range tl {
		reg.Register(tool)
	}
	return &Engine{
		LLM:                  &emptyTerminalProvider{},
		Tools:                reg,
		MaxSteps:             1,
		ToolOutputTokenLimit: limit,
	}
}

func TestToolResultsAreClippedOnceAtBoundary(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("H", 10_000)
	tail := strings.Repeat("T", 10_000)
	middle := strings.Repeat("M", 200_000)
	eng := newToolOutputEngine(t, 1_000, &blobTool{name: "shell", blob: head + middle + tail})

	msg := eng.executeToolCall(context.Background(), llm.ToolCall{ID: "call_1", Name: "shell", Args: json.RawMessage(`{}`)})
	require.Equal(t, "tool", msg.Role)
	require.Equal(t, "call_1", msg.ToolID)
	require.LessOrEqual(t, len([]rune(msg.Content)), budget.ToolOutputCharBudget(1_000)+200)
	require.Contains(t, msg.Content, "tokens truncated from the middle")
	require.True(t, strings.HasPrefix(msg.Content, `{"content":"HHHH`), "head must survive")
	require.True(t, strings.HasSuffix(msg.Content, `TTTT"}`), "tail must survive")
	require.NotContains(t, msg.Content, "MMMM")
}

func TestToolResultsUseDefaultLimitWhenUnset(t *testing.T) {
	t.Parallel()
	blob := strings.Repeat("x", budget.ToolOutputCharBudget(0)*2)
	eng := newToolOutputEngine(t, 0, &blobTool{name: "shell", blob: blob})
	msg := eng.executeToolCall(context.Background(), llm.ToolCall{ID: "call_1", Name: "shell", Args: json.RawMessage(`{}`)})
	require.LessOrEqual(t, len([]rune(msg.Content)), budget.ToolOutputCharBudget(0)+200)
	require.Contains(t, msg.Content, "tokens truncated")
}

func TestToolResultClipCanBeDisabled(t *testing.T) {
	t.Parallel()
	blob := strings.Repeat("x", budget.ToolOutputCharBudget(0)*2)
	eng := newToolOutputEngine(t, -1, &blobTool{name: "shell", blob: blob})
	msg := eng.executeToolCall(context.Background(), llm.ToolCall{ID: "call_1", Name: "shell", Args: json.RawMessage(`{}`)})
	require.Contains(t, msg.Content, blob)
	require.NotContains(t, msg.Content, "truncated")
}

func TestFileReadResultsAreNotClippedAtBoundary(t *testing.T) {
	t.Parallel()
	blob := strings.Repeat("x", budget.ToolOutputCharBudget(100)*3)
	eng := newToolOutputEngine(t, 100, &blobTool{name: "file_read", blob: blob})
	msg := eng.executeToolCall(context.Background(), llm.ToolCall{ID: "call_1", Name: "file_read", Args: json.RawMessage(`{}`)})
	require.Contains(t, msg.Content, blob)
	require.NotContains(t, msg.Content, "truncated")
}

// The pre-dispatch context budget must not shrink a tool result that the
// boundary already bounded: one truncation layer only.
func TestEnforceContextBudgetLeavesBoundedToolResultsIntact(t *testing.T) {
	t.Parallel()
	blob := strings.Repeat("x", budget.ToolOutputCharBudget(0)-100)
	eng := &Engine{LLM: &emptyTerminalProvider{}, Tools: tools.NewRegistry(), ContextWindowTokens: 200_000}
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "run it"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "shell"}}},
		{Role: "tool", ToolID: "call_1", Content: blob},
		{Role: "user", Content: "and now?"},
	}
	out := eng.enforceContextBudget(context.Background(), msgs, nil)
	require.Len(t, out, len(msgs))
	require.Equal(t, blob, out[3].Content)
}
