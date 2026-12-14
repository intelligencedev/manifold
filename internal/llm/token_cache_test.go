package llm

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTokenCacheScopeAndLimit(t *testing.T) {
	t.Parallel()
	var c TokenCache
	first, second := new(TokenScope), new(TokenScope)
	c.Set(first, "repeat", 8)
	n, ok := c.Get(first, "repeat")
	require.True(t, ok)
	require.Equal(t, 8, n)
	_, ok = c.Get(second, "repeat")
	require.False(t, ok)
	c.Set(second, "repeat", -1)
	_, ok = c.Get(second, "repeat")
	require.False(t, ok)
	for i := range maxTokenEntries {
		c.Set(first, strconv.Itoa(i), i+1)
	}
	require.LessOrEqual(t, len(c.entries), maxTokenEntries)
	_, ok = c.Get(first, "repeat")
	require.False(t, ok)
}

func TestEstimateNonTextTokens(t *testing.T) {
	t.Parallel()
	m := Message{Content: "content", ToolCalls: []ToolCall{{Name: "tool", Args: json.RawMessage(`{"id":1}`)}}, Images: []GeneratedImage{{Data: []byte("opaque")}}, Compaction: &CompactionItem{EncryptedContent: "opaque"}}
	n := EstimateToolCallTokens(m.ToolCalls) + EstimateImageTokens(m.Images) + m.Compaction.EstimatedTokens()
	require.Equal(t, n, EstimateNonTextTokens(m))
	require.Equal(t, EstimateTokens(m.Content)+n, EstimateTokensForMessages([]Message{m}))
}
