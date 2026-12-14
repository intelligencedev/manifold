package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

type observedTool struct {
	name string
	err  error
}

func (t observedTool) Name() string                                       { return t.name }
func (t observedTool) JSONSchema() map[string]any                         { return nil }
func (t observedTool) Call(context.Context, json.RawMessage) (any, error) { return nil, t.err }

func TestToolSignalsByClass(t *testing.T) {
	t.Parallel()
	rec := signalstest.New(t, nil)
	ctx := signals.WithRecorder(t.Context(), rec)
	for _, tool := range []observedTool{{"multi_tool_use.parallel", nil}, {"file_read", durable.ErrSuspended}, {"terminal_read", context.Canceled}, {"browser", nil}, {"rag_search", context.DeadlineExceeded}} {
		_, err := Call(ctx, tool, nil)
		require.ErrorIs(t, err, tool.err)
	}
	results := signalstest.Of[signals.ToolEnded](rec)
	require.Len(t, results, 3)
	require.Equal(t, signals.OutcomeCancelled, results[0].Outcome)
	require.Equal(t, signals.ToolTerminal, results[0].Class)
	require.Equal(t, signals.OutcomeSuccess, results[1].Outcome)
	require.Equal(t, signals.ToolBrowser, results[1].Class)
	require.Equal(t, signals.OutcomeTimeout, results[2].Outcome)
	require.Equal(t, signals.ToolRetrieval, results[2].Class)
}
