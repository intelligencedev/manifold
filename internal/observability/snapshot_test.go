package observability

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestSnapshotCountsOutcomesAndUsageOnce(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	h, err := openHistory(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	r.history.Store(h)
	now := time.Now().UTC()
	fixture := historyFixture(t, now)
	batch := []logRecord{fixture, fixture}
	for i, result := range []signals.Outcome{signals.OutcomeSuccess, signals.OutcomeCancelled, signals.OutcomeTimeout} {
		ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: signals.NewID("run"), Operation: signals.OperationChat})
		end, ok := signalRecord(ctx, signals.RunEnded{Mode: signals.ModeStreamed, Outcome: result})
		require.True(t, ok)
		batch = append(batch, end)
		if i == 2 {
			continue
		}
		visible, ok := signalRecord(ctx, signals.RunFirstVisible{Mode: signals.ModeStreamed, Duration: 500 * time.Millisecond})
		require.True(t, ok)
		batch = append(batch, visible)
	}
	require.NoError(t, h.write(t.Context(), now, batch))
	snap, err := r.Overview(t.Context(), "24h")
	require.NoError(t, err)
	require.Equal(t, int64(3), snap.Runs.Ended)
	require.Equal(t, int64(1), snap.Runs.Cancelled)
	require.InDelta(t, .5, *snap.SuccessRate, .0001)
	require.Equal(t, uint64(2), snap.FirstVisible.Samples)
	require.NotNil(t, snap.FirstVisible.Median)
	require.Nil(t, snap.FirstVisible.P95)
	require.Equal(t, int64(15), snap.Measured.Input)
	require.Equal(t, int64(5), snap.Measured.Output)
	require.True(t, snap.Partial)
	require.Len(t, snap.Providers, 1)
	require.LessOrEqual(t, len(snap.Points), 61)
	require.Equal(t, int64(1), snap.Providers[0].Attempts)
	_, err = r.Overview(t.Context(), "5y")
	require.ErrorIs(t, err, ErrQuery)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = r.Overview(ctx, "1h")
	require.ErrorIs(t, err, context.Canceled)
}

func TestSnapshotNoInventedRate(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	snap, err := r.Overview(t.Context(), "1h")
	require.NoError(t, err)
	require.True(t, snap.Partial)
	require.Nil(t, snap.SuccessRate)
	require.False(t, snap.Persistent)
	require.Nil(t, snap.FirstVisible.P95)
}
