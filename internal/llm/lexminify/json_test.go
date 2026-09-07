package lexminify

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestMinifyPreservesJSONWithArbitraryFileText(t *testing.T) {
	t.Parallel()
	for _, content := range []string{
		"Please note that the configuration contains important information. {",
		"A closing brace } before another opening brace {",
		`Unbalanced [ array and a quote " with a backslash \`,
		"Unicode 日本語 🌍\n\tand significant whitespace  ",
	} {
		t.Run(content, func(t *testing.T) {
			payload, err := json.Marshal(map[string]any{"content": content, "encoding": "utf-8", "next_offset_bytes": len(content)})
			require.NoError(t, err)
			for level := Off; level <= L5Aggressive; level++ {
				for _, raw := range []string{string(payload), " \n" + string(payload) + "\n ", "[" + string(payload) + "]"} {
					require.Equal(t, raw, MinifyString(raw, level))
					messages := []llm.Message{{Role: "tool", Content: raw}}
					result := MinifyMessages(messages, Options{Level: level})
					require.Equal(t, messages, result.Messages)
					require.False(t, result.Changed)
				}
			}
		})
	}
}
