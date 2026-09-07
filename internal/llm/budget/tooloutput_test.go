package budget

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClipToolOutputKeepsSmallContent(t *testing.T) {
	t.Parallel()
	in := strings.Repeat("a", 100)
	out, clipped := ClipToolOutput(in, 1000)
	require.False(t, clipped)
	require.Equal(t, in, out)
}

func TestClipToolOutputKeepsHeadAndTail(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("H", 5_000)
	middle := strings.Repeat("M", 50_000)
	tail := strings.Repeat("T", 5_000)
	out, clipped := ClipToolOutput(head+middle+tail, 1_000) // 4_000 rune budget
	require.True(t, clipped)
	require.True(t, strings.HasPrefix(out, strings.Repeat("H", 2_000)), "head must be preserved")
	require.True(t, strings.HasSuffix(out, strings.Repeat("T", 2_000)), "tail must be preserved")
	require.Contains(t, out, "tokens truncated from the middle")
	require.NotContains(t, out, "M", "middle must be removed")
	require.LessOrEqual(t, len([]rune(out)), 4_000+160)
}

func TestClipToolOutputDefaultsLimit(t *testing.T) {
	t.Parallel()
	in := strings.Repeat("x", ToolOutputCharBudget(0)+5_000)
	out, clipped := ClipToolOutput(in, 0)
	require.True(t, clipped)
	require.Less(t, len([]rune(out)), len([]rune(in)))
	require.Equal(t, DefaultToolOutputTokenLimit*ApproxCharsPerToken, ToolOutputCharBudget(0))
	require.Equal(t, 400, ToolOutputCharBudget(100))
}

func TestClipToolOutputReportsRemovedTokens(t *testing.T) {
	t.Parallel()
	in := strings.Repeat("x", 8_000)
	out, clipped := ClipToolOutput(in, 1_000) // keep 4_000 runes, remove 4_000 (~1_000 tokens)
	require.True(t, clipped)
	require.Contains(t, out, "~1000 tokens truncated")
}

func TestTruncateMiddleHandlesUTF8(t *testing.T) {
	t.Parallel()
	in := strings.Repeat("é", 50)
	out, removed := TruncateMiddle(in, 10, func(n int) string { return "|" })
	require.Equal(t, 40, removed)
	require.Equal(t, strings.Repeat("é", 5)+"|"+strings.Repeat("é", 5), out)
	out, removed = TruncateMiddle(in, 0, nil)
	require.Zero(t, removed)
	require.Equal(t, in, out)
}
