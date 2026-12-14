package memory

import (
	"manifold/internal/llm"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestRuntimeBudgetIncludesTruncation(t *testing.T) {
	t.Parallel()
	for _, token := range []int{1, 2, 3, 10, 20, 64, 100, 200, 2200} {
		for _, text := range []string{strings.Repeat("ascii ", 4000), strings.Repeat("猫星🍎", 4000)} {
			block, _ := buildRuntimeContext(map[string]string{"magma": text}, token)
			require.True(t, block.Truncated)
			require.NotEmpty(t, block.Text)
			require.True(t, utf8.ValidString(block.Text))
			require.LessOrEqual(t, llm.EstimateTokens(block.Text), token)
			require.Equal(t, llm.EstimateTokens(block.Text), block.TokenEstimate)
		}
	}
}
