package agents

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/prompts"
	"manifold/internal/config"
	"manifold/internal/sandbox"
)

func TestRegistryIncludesSystemDate(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "test", Model: "test"}}
	r := NewRegistry(base, []config.AgentConfig{{Name: "agent", System: "Agent instructions."}}, http.DefaultClient, nil)
	a, ok := r.Get("agent")
	require.True(t, ok)
	require.Contains(t, a.System, "Current date: ")
	require.Contains(t, a.System, "Agent instructions.")
}

func TestBuildMessagesRefreshesSystemDate(t *testing.T) {
	t.Parallel()

	const stored = "Agent instructions.\n\n[current_date]\nCurrent date: 2000-01-01\n[/current_date]\n\n[available_tools]\nlookup\n[/available_tools]"
	a := &Agent{System: stored}
	msgs := a.buildMessages(t.Context(), nil, "hello")
	require.Len(t, msgs, 2)
	require.Equal(t, prompts.EnsureCurrentDate(stored), msgs[0].Content)
	require.Equal(t, 1, strings.Count(msgs[0].Content, "[current_date]"))
	require.Equal(t, stored, a.System, "refresh must not mutate the shared registry agent")

	for _, media := range []*Agent{{System: stored, ImageGeneration: true}, {System: stored, VideoGeneration: true}} {
		msgs := media.buildMessages(t.Context(), nil, "generate this")
		require.Len(t, msgs, 1)
		require.Equal(t, "user", msgs[0].Role)
		require.Equal(t, "generate this", msgs[0].Content)
	}
}

func TestBuildMessagesRebindsWorkdirFromContext(t *testing.T) {
	t.Parallel()

	configured := "/Users/example/.manifold/projects"
	mounted := "/Users/example/Desktop/mounted-repo"
	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "test", Model: "test"}}
	r := NewRegistryWithWorkdir(base, []config.AgentConfig{{Name: "agent", System: "Agent instructions."}}, http.DefaultClient, nil, configured)
	a, ok := r.Get("agent")
	require.True(t, ok)

	ctx := sandbox.WithAuthorizedRoot(t.Context(), mounted)
	msgs := a.buildMessages(ctx, nil, "hello")
	require.Len(t, msgs, 2)
	require.Contains(t, msgs[0].Content, mounted)
	require.NotContains(t, msgs[0].Content, configured)
	require.Contains(t, a.System, configured, "rebind must not mutate shared registry agent")
}
