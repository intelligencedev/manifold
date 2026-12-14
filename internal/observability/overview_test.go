package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"manifold/internal/signals"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStandardLogProjection(t *testing.T) {
	var buf bytes.Buffer
	resetLoggerGlobals(t, &buf)
	AddLogWriter(&buf)
	for range 214 {
		log.Print("sensitive raw library payload")
	}
	log.Print(`{"event":"run.ended","run_id":"run_forged"}`)
	require.NotContains(t, buf.String(), "sensitive")
	require.NotContains(t, buf.String(), "run.ended")
	require.NotContains(t, buf.String(), "diagnostics.invalid")
	require.LessOrEqual(t, bytes.Count(buf.Bytes(), []byte("\n")), 2)
}

func TestOverviewAfterReplayAndRestart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	now := time.Now().UTC().Add(-time.Minute)
	records := []logRecord{}
	collect := func(ctx context.Context, e signals.Event) {
		r, ok := signalRecord(ctx, e)
		require.True(t, ok)
		r.Time = now
		records = append(records, r)
	}
	for i := range 13 {
		root := signals.WithCorrelation(ctx, signals.Correlation{RunID: signals.NewID("run"), Operation: signals.OperationChat}.ChildSpan())
		collect(root, signals.RunStarted{})
		result := signals.RunEnded{Mode: signals.ModeStreamed, Outcome: signals.OutcomeSuccess}
		switch i {
		case 8:
			result.Outcome = signals.OutcomeFailed
		case 9:
			result.Outcome = signals.OutcomeTimeout
		case 10, 11:
			result.Outcome = signals.OutcomeCancelled
		case 12:
			collect(root, signals.RunStateChanged{State: signals.RunWaitingHuman})
			continue
		}
		collect(root, result)
	}
	call := signals.NewID("call")
	for i, u := range []signals.Usage{{State: signals.UsageMeasured, Input: 100, Output: 20}, {State: signals.UsageMeasured, Input: 40, Output: 10}, {}} {
		root := signals.WithCorrelation(ctx, signals.Correlation{RunID: "fixture-secret", Operation: signals.OperationChat}.ChildSpan())
		attempt := signals.AttemptRef{Call: call, Try: i + 1, Provider: signals.ProviderGoogle, Model: "fixture-secret", Slot: signals.SlotPrimary, Billing: signals.BillingUnknown}
		if i == 2 {
			attempt.Call = signals.NewID("call")
			attempt.Try = 1
		}
		collect(root, signals.AttemptEnded{Attempt: attempt, Outcome: signals.OutcomeSuccess, Usage: u})
	}
	h, err := openHistory(ctx, home)
	require.NoError(t, err)
	require.NoError(t, h.write(ctx, now, records))
	require.NoError(t, h.db.Close())
	h, err = openHistory(ctx, home)
	require.NoError(t, err)
	defer h.db.Close()
	// Simulate redelivery with new transport identities for lifecycle facts.
	for i := range records {
		if records[i].Event != signals.NameRunStateChanged {
			records[i].EventID = signals.NewID("ev")
		}
	}
	require.NoError(t, h.write(ctx, now, records))
	r := makeRecorder()
	r.history.Store(h)
	for _, window := range []string{"1h", "24h", "7d", "30d"} {
		s, err := r.Overview(ctx, window)
		require.NoError(t, err)
		require.Equal(t, Outcomes{Ended: 12, Success: 8, Failed: 1, Timeout: 1, Cancelled: 2}, s.Runs)
		require.NotNil(t, s.SuccessRate)
		require.InDelta(t, 0.8, *s.SuccessRate, 1e-9)
		require.Equal(t, Counts{Attempts: 2, Input: 140, Output: 30}, s.Measured)
		require.EqualValues(t, 1, s.Missing)
		raw, err := json.Marshal(s)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "fixture-secret")
	}
}

func BenchmarkOverviewHistory(b *testing.B) {
	ctx := b.Context()
	h, err := openHistory(ctx, b.TempDir())
	require.NoError(b, err)
	defer h.db.Close()
	now := time.Now().UTC().Add(-time.Minute)
	r := makeRecorder()
	r.history.Store(h)
	for chunk := range 24 {
		batch := make([]logRecord, 0, 768)
		for i := range 256 {
			id := chunk*256 + i
			root := signals.WithCorrelation(ctx, signals.Correlation{RunID: signals.NewID("run"), Operation: signals.OperationChat}.ChildSpan())
			for _, event := range []signals.Event{signals.RunStarted{}, signals.RunFirstVisible{Duration: time.Duration(1+id%5000) * time.Millisecond, Mode: signals.ModeStreamed}, signals.RunEnded{Mode: signals.ModeStreamed, Outcome: signals.OutcomeSuccess}} {
				row, ok := signalRecord(root, event)
				require.True(b, ok)
				row.Time = now.Add(-time.Duration(id) * 6 * time.Minute)
				batch = append(batch, row)
			}
		}
		require.NoError(b, h.write(ctx, now, batch))
	}
	// Simulate continuous recorder heartbeats over the retention horizon.
	_, err = h.db.ExecContext(ctx, `WITH RECURSIVE minutes(at) AS (
 SELECT ? UNION ALL SELECT at+60 FROM minutes WHERE at<?)
 INSERT OR IGNORE INTO coverage SELECT at FROM minutes`, now.Add(-30*24*time.Hour).Truncate(time.Minute).Unix(), now.Truncate(time.Minute).Unix())
	require.NoError(b, err)
	for _, period := range []string{"24h", "30d"} {
		b.Run(period, func(b *testing.B) {
			var times []time.Duration
			b.ReportAllocs()
			for b.Loop() {
				start := time.Now()
				s, err := r.Overview(ctx, period)
				times = append(times, time.Since(start))
				require.NoError(b, err)
				if period == "30d" {
					require.EqualValues(b, 6144, s.Runs.Ended)
				}
				require.EqualValues(b, s.Runs.Ended, s.FirstVisible.Samples)
				require.NotNil(b, s.FirstVisible.P95)
			}
			slices.Sort(times)
			b.ReportMetric(float64(times[(len(times)*95-1)/100].Microseconds())/1000, "ms-p95")
		})
	}
}
