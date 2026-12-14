package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

type correlationProbe struct{ aliasTestTool }

func (correlationProbe) Call(ctx context.Context, _ json.RawMessage) (any, error) {
	return signals.CorrelationFrom(ctx), ctx.Err()
}

func TestCallScopesToolSpans(t *testing.T) {
	root := signals.Correlation{RunID: "root", TaskID: "child", Attempt: 2, Operation: signals.OperationChat}.ChildSpan()
	ctx := signals.WithCorrelation(t.Context(), root)
	var previous string
	for range 2 {
		got, err := Call(ctx, correlationProbe{}, nil)
		require.NoError(t, err)
		span := got.(signals.Correlation)
		require.NotEmpty(t, span.SpanID)
		require.NotEqual(t, previous, span.SpanID)
		previous = span.SpanID
		require.Equal(t, root.SpanID, span.ParentSpanID)
		span.SpanID, span.ParentSpanID = root.SpanID, ""
		require.Equal(t, root, span)
	}
	require.Equal(t, root, signals.CorrelationFrom(ctx))
}
