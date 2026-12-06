package budget

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The default reserve (25k) is sized for large context windows. Against a small
// window it consumed most of the budget, so every tool result was evicted and
// the agent re-planned the same call forever. The reserve must stay a minority
// share of the window.
func TestEffectiveReserveNeverStarvesSmallWindows(t *testing.T) {
	cases := []struct {
		name      string
		ctxWindow int
		reserve   int
		wantMax   int
	}{
		{"32k window with 25k default reserve", 32_000, 25_000, 8_000},
		{"128k window keeps the full reserve", 128_000, 25_000, 25_000},
		{"400k window keeps the full reserve", 400_000, 25_000, 25_000},
		{"tiny window", 8_000, 25_000, 2_000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EffectiveReserve(tc.ctxWindow, tc.reserve)
			require.LessOrEqual(t, got, tc.wantMax)
			require.Greater(t, tc.ctxWindow-got, 0, "usable budget must be positive")
		})
	}
}

// A 32k window must retain enough room for a realistic tool result.
func TestSmallWindowKeepsUsableBudget(t *testing.T) {
	usable := 32_000 - EffectiveReserve(32_000, 25_000)
	require.GreaterOrEqual(t, usable, 24_000,
		"a 32k window should keep most of its budget for conversation")
}

func TestEffectiveReserveHonorsSmallExplicitReserve(t *testing.T) {
	require.Equal(t, 2_000, EffectiveReserve(32_000, 2_000))
}

func TestEffectiveReserveHandlesNonPositiveInputs(t *testing.T) {
	require.Equal(t, 0, EffectiveReserve(0, 25_000))
	require.Equal(t, 0, EffectiveReserve(32_000, 0))
	require.Equal(t, 0, EffectiveReserve(32_000, -5))
}

func TestUsableInputAndSummaryTail(t *testing.T) {
	t.Parallel()
	require.Equal(t, 24_000, UsableInput(32_000, 25_000, 0))
	require.Equal(t, 175_000, UsableInput(200_000, 25_000, 0))
	require.Equal(t, 100_000, UsableInput(200_000, 25_000, 100_000))
	require.Equal(t, 20_000, SummaryTailTokens(100_000, 10_000, 5_000, 0))
	require.Equal(t, 15_000, SummaryTailTokens(100_000, 10_000, 5_000, 30))
	require.Zero(t, SummaryTailTokens(100_000, 40_000, 5_000, 0))
}
