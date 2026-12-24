package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

type chatRecorder struct {
	llm.Provider
	got *[]llm.Message
}

func (r chatRecorder) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	*r.got = msgs
	return llm.Message{Content: "ok"}, nil
}

func TestLLMAdapterSendsSystemPromptFirst(t *testing.T) {
	t.Parallel()

	var got []llm.Message
	adapter := NewLLMAdapter(chatRecorder{got: &got}, "model")

	_, err := adapter.Complete(t.Context(), Request{System: "system", Prompt: "user"})
	require.NoError(t, err)
	require.Equal(t, []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "user"}}, got)

	_, err = adapter.Complete(t.Context(), Request{Prompt: "user"})
	require.NoError(t, err)
	require.Equal(t, []llm.Message{{Role: "user", Content: "user"}}, got)
}
