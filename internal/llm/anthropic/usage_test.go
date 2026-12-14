package anthropic

import (
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/stretchr/testify/require"
)

func TestCumulativeUsage(t *testing.T) {
	t.Parallel()
	var total sdk.MessageDeltaUsage
	first := sdk.MessageDeltaUsage{CacheCreationInputTokens: 3, CacheReadInputTokens: 7, InputTokens: 9, OutputTokens: 1}
	accumulateUsage(&total, first)
	accumulateUsage(&total, first)
	accumulateUsage(&total, sdk.MessageDeltaUsage{OutputTokens: 10})
	require.Equal(t, 19, usagePromptTokens(total.CacheCreationInputTokens, total.CacheReadInputTokens, total.InputTokens))
	require.Equal(t, int64(10), total.OutputTokens)
	require.Equal(t, int64(7), total.CacheReadInputTokens)
}
