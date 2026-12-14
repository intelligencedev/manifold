package observability

import (
	"context"
	"testing"
	"time"

	"manifold/internal/signals"

	"github.com/stretchr/testify/require"
)

func TestReconcileRuns(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := NewDesktopRecorder(t.TempDir())
	defer r.Shutdown(ctx)
	id := "dtask_fixture"
	r.Record(signals.WithCorrelation(ctx, signals.Correlation{Operation: signals.OperationChat, RunID: id, TaskID: id}), signals.RunStarted{})
	before, err := r.History(ctx, "update", 1, true)
	require.NoError(t, err)
	end := signals.RunEnded{Outcome: signals.OutcomeFailed, Error: signals.ErrProviderTimeout, Wall: time.Second}
	fact := RunCompletion{ID: id, At: time.Now().UTC(), End: end}
	for _, bad := range []RunCompletion{
		{At: fact.At, End: end},
		{ID: id, End: end},
		{ID: id, At: fact.At.Add(time.Hour), End: end},
		{ID: id, At: fact.At, End: signals.RunEnded{Outcome: "invalid"}},
	} {
		require.ErrorIs(t, r.ReconcileRuns(ctx, []RunCompletion{fact, bad}), ErrQuery)
	}
	require.ErrorIs(t, r.ReconcileRuns(ctx, make([]RunCompletion, 257)), ErrQuery)
	stop, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, r.ReconcileRuns(stop, []RunCompletion{fact}), context.Canceled)
	overview, err := r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.Zero(t, overview.Runs.Ended)
	require.NoError(t, r.ReconcileRuns(ctx, []RunCompletion{fact, fact, {ID: "unknown", At: fact.At, End: end}}))
	after, err := r.History(ctx, "status", 0, false)
	require.NoError(t, err)
	require.Equal(t, before.Events, after.Events, "paused detail must stay paused")
	overview, err = r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.EqualValues(t, 1, overview.Runs.Ended)
	require.NoError(t, r.Shutdown(ctx))
	require.ErrorIs(t, r.ReconcileRuns(ctx, []RunCompletion{fact}), errHistory)
}
