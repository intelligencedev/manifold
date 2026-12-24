package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestMeterTokensTotalsMeasuredCalls(t *testing.T) {
	t.Parallel()

	var forwarded int
	parent := signals.WithRecorder(t.Context(), signals.RecorderFunc(func(context.Context, signals.Event) { forwarded++ }))
	ctx, total := MeterTokens(parent)
	recorder := signals.RecorderFrom(ctx)

	measured := signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: signals.Usage{State: signals.UsageMeasured, Input: 10, Output: 5}}
	recorder.Record(ctx, measured)
	recorder.Record(ctx, signals.AttemptEnded{Outcome: signals.OutcomeFailed})
	recorder.Record(ctx, measured)
	require.Equal(t, 30, total())
	require.Equal(t, 3, forwarded)

	recorder.Record(ctx, signals.AttemptEnded{Outcome: signals.OutcomeSuccess, Usage: signals.Usage{State: signals.UsageEstimated, Input: 1}})
	require.Zero(t, total(), "a partial total is not shown")
}
