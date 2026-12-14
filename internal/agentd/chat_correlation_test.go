package agentd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/config"
	"manifold/internal/signals"
)

func TestChatCorrelationReachesStreamCallbacks(t *testing.T) {
	ctx := chatRunContext(t.Context(), "root")
	root := signals.CorrelationFrom(ctx)
	require.Equal(t, "root", root.RunID)
	require.Equal(t, signals.OperationChat, root.Operation)
	require.NotEmpty(t, root.TraceID)
	require.NotEmpty(t, root.SpanID)
	a := &app{cfg: &config.Config{}}
	stream, cancel, _ := a.streamExecutionContext(streamExecutionContextRequest{RunContext: ctx, RunID: "root", Engine: &agent.Engine{}})
	defer cancel()
	child := chatRunContext(stream, "delegated")
	require.Equal(t, root, signals.CorrelationFrom(child))
	cancel()
	require.ErrorIs(t, child.Err(), context.Canceled)
	require.Equal(t, root, signals.CorrelationFrom(context.WithoutCancel(child)))
}
