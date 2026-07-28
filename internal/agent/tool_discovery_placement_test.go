package agent

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/prompts"
	"manifold/internal/llm"
)

// The whole point of carrying the directive in UserPromptContext is that the
// system prompt stays byte-identical across turns so provider prompt caches keep
// hitting. Assert the placement, not just the text.
func TestToolDiscoveryDirectiveLandsInUserTurnNotSystem(t *testing.T) {
	system := "You are an orchestrator."
	msgs := []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "What are the top AI news today?"},
	}

	directive := prompts.ToolDiscoveryUserDirective()
	out := AddRuntimeContextToCurrentUserMessage(msgs, directive)

	require.Equal(t, system, out[0].Content, "system prompt must stay unchanged for cache reuse")
	require.Contains(t, out[1].Content, "[tool_discovery_directive]")
	require.Contains(t, out[1].Content, "What are the top AI news today?",
		"the user's own request must survive alongside the directive")
}

// Repeated turns must not accumulate copies of the directive.
func TestToolDiscoveryDirectiveNotDuplicatedAcrossTurns(t *testing.T) {
	directive := prompts.ToolDiscoveryUserDirective()
	msgs := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "first question"},
	}
	msgs = AddRuntimeContextToCurrentUserMessage(msgs, directive)

	// A later turn appends a fresh user message; only it should carry the block.
	msgs = append(msgs,
		llm.Message{Role: "assistant", Content: "answer"},
		llm.Message{Role: "user", Content: "second question"},
	)
	msgs = AddRuntimeContextToCurrentUserMessage(msgs, directive)

	total := 0
	for _, m := range msgs {
		total += strings.Count(m.Content, "[tool_discovery_directive]")
	}
	require.Equal(t, 2, total, "each live user turn carries exactly one directive")
	require.Contains(t, msgs[len(msgs)-1].Content, "[tool_discovery_directive]")
}
