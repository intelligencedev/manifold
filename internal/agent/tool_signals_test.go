package agent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
	"manifold/internal/tools"
)

func TestToolSignalsCountInvocationsOnly(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	ctx := signals.WithRecorder(t.Context(), rec)
	registry := tools.NewRegistry()
	registry.Register(panicAgentTool{})
	eng := &Engine{Tools: registry}
	for _, name := range []string{"boom", "browser", "file_read", "terminal_start", "private-extension"} {
		payload, err := eng.executeToolCallPayload(ctx, llm.ToolCall{Name: name})
		require.NoError(t, err)
		require.Contains(t, string(payload), "error")
	}
	events := signalstest.Of[signals.ToolEnded](rec)
	require.Len(t, events, 1)
	require.Equal(t, signals.ToolOther, events[0].Class)
	require.Equal(t, signals.OutcomeFailed, events[0].Outcome)
}
