package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestEngineSummarizesAllSelectedHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	msgs := []llm.Message{{Role: "system", Content: "static"}}
	for i := 1; i <= 100; i++ {
		msgs = append(msgs, llm.Message{Role: "assistant", Content: fmt.Sprintf("FACT-%03d ", i) + strings.Repeat("data", 500)})
	}
	msgs = append(msgs, llm.Message{Role: "user", Content: "latest user"})
	var prompts []string
	provider := &summaryRecordingProvider{respond: func(messages []llm.Message) string {
		t.Helper()
		require.Less(t, llm.EstimateTokensForMessages(messages), 6_500)
		prompt := messages[len(messages)-1].Content
		prompts = append(prompts, prompt)
		var facts []string
		for _, fact := range []string{"FACT-001", "FACT-050", "FACT-100"} {
			if strings.Contains(prompt, fact) {
				facts = append(facts, fact)
			}
		}
		return "summary " + strings.Join(facts, " ")
	}}
	e := &Engine{LLM: provider, ContextWindowTokens: 40_000, SummaryMinKeepLastMessages: 1, SummaryMaxSummaryChunkTokens: 4096}
	out := e.buildSummarizedMessages(ctx, msgs[:1], msgs[1:101], msgs[101:], 1)
	require.Len(t, out, 3)
	require.Equal(t, "latest user", out[2].Content)
	for _, fact := range []string{"FACT-001", "FACT-050", "FACT-100"} {
		require.Contains(t, out[1].Content, fact)
	}
	require.Greater(t, len(prompts), 1)
}

type summaryRecordingProvider struct {
	summaryOnlyProvider
	respond func([]llm.Message) string
}

func (p *summaryRecordingProvider) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	return llm.Message{Role: "assistant", Content: p.respond(msgs)}, nil
}

func TestEngineSnapshotsInstructionsForEachReduction(t *testing.T) {
	t.Parallel()
	current := "Keep release identifiers."
	expected := current
	calls := 0
	engine := &Engine{ContextWindowTokens: 16000, SummaryMaxSummaryChunkTokens: 512,
		SummaryInstructions: func() string { return current },
		LLM: &summaryRecordingProvider{respond: func(messages []llm.Message) string {
			require.True(t, strings.HasPrefix(messages[0].Content, expected+"\n"))
			calls++
			current = "Keep verification results."
			return "concise result"
		}},
	}
	input := []llm.Message{{Role: "user", Content: strings.Repeat("release ", 2500)}}
	engine.buildSummarizedMessages(t.Context(), nil, input, nil, 0)
	require.Greater(t, calls, 1)
	expected = current
	calls = 0
	engine.buildSummarizedMessages(t.Context(), nil, input, nil, 0)
	require.Greater(t, calls, 1)
}
