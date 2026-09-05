package budget

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestFitPreservesFileReadBeyondMessageCap(t *testing.T) {
	t.Parallel()
	payload := `{"content":"` + strings.Repeat("x", 100_000) + `","next_offset_bytes":100000}`
	for _, toolName := range []string{"file_read", "other_tool"} {
		t.Run(toolName, func(t *testing.T) {
			messages := []llm.Message{
				{Role: "system", Content: "system"},
				{Role: "user", Content: "read a file"},
				{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "read", Name: toolName}}},
				{Role: "tool", ToolID: "read", Content: payload},
			}
			out := Fit(messages, 128_000, 25_000, 1024)
			require.Len(t, out, len(messages))
			// Every tool result is left intact by the per-message cap: tool output
			// is bounded exactly once when the tool message is created.
			require.Equal(t, payload, out[3].Content)
			require.Equal(t, out, Fit(out, 128_000, 25_000, 1024))
			require.Equal(t, payload, messages[3].Content)
		})
	}
}

func TestFitStillEnforcesTotalBudgetWithFileReads(t *testing.T) {
	t.Parallel()
	messages := []llm.Message{
		{Role: "system", Content: "system"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "old", Name: "file_read"}}},
		{Role: "tool", ToolID: "old", Content: strings.Repeat("x", 100_000)},
		{Role: "user", Content: "current question"},
	}
	out := Fit(messages, 8_000, 1_000, 1024)
	require.LessOrEqual(t, EstimateTokens(out), 7_000)
	require.Equal(t, "current question", out[len(out)-1].Content)
	require.Equal(t, "system", out[0].Content)
}
