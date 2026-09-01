package harness

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestFileReadSurvivesHarnessMessageClipping(t *testing.T) {
	t.Parallel()
	payload := `{"content":"` + strings.Repeat("x", 100_000) + `","next_offset_bytes":100000}`
	messages := WrapMessages([]llm.Message{
		{Role: "user", Content: "read"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "read", Name: "file_read"}}},
		{Role: "tool", ToolID: "read", Content: payload},
	})
	messages[2].Meta = MessageMeta{Type: MessageTypeTool, ToolName: "file_read", ToolCallID: "read"}
	out, count := truncateOldToolResults(messages, nil, nil, 1024)
	require.Zero(t, count)
	require.Equal(t, payload, out[2].Message.Content)
	out, changed := enforceCompactBudget(messages, 100_000, 1024, nil, nil)
	require.False(t, changed)
	require.Equal(t, payload, out[2].Message.Content)
	require.Equal(t, payload, messages[2].Message.Content)
}

func TestFileReadCanStillBeCompactedUnderContextPressure(t *testing.T) {
	t.Parallel()
	messages := WrapMessages([]llm.Message{
		{Role: "user", Content: "read"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "read", Name: "file_read"}}},
		{Role: "tool", ToolID: "read", Content: strings.Repeat("x", 100_000)},
	})
	messages[2].Meta = MessageMeta{Type: MessageTypeTool, ToolName: "file_read", ToolCallID: "read"}
	out, changed := enforceCompactBudget(messages, 1000, 1024, nil, nil)
	require.True(t, changed)
	require.Contains(t, out[2].Message.Content, "[COMPACTED tool result:")
	require.NotContains(t, out[2].Message.Content, "[TRUNCATED]")
}
