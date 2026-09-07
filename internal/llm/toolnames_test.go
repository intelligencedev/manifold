package llm

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToolCallNames(t *testing.T) {
	t.Parallel()
	require.Empty(t, ToolCallNames(nil))
	messages := []Message{
		{Role: "tool", ToolCalls: []ToolCall{{ID: "ignored", Name: "file_read"}}},
		{Role: "assistant", ToolCalls: []ToolCall{
			{ID: " read ", Name: "file_read"},
			{ID: "other", Name: "cli"},
			{ID: " ", Name: "file_read"},
		}},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "last", Name: "file_write"}}},
	}
	require.Equal(t, map[string]string{"read": "file_read", "other": "cli", "last": "file_write"}, ToolCallNames(messages))
	require.Equal(t, " read ", messages[1].ToolCalls[0].ID, "indexing must not mutate calls")
}
