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

func TestUpgradeKeepsCountersAndSeparatesToolClasses(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	h, err := openHistory(t.Context(), home)
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, h.write(t.Context(), now, []logRecord{historyFixture(t, now)}))
	for _, q := range []string{"DROP TABLE estimate", "DROP TABLE coverage", "DROP TABLE retention", "DROP INDEX detail_kind", "ALTER TABLE bucket RENAME COLUMN family TO provider", "PRAGMA user_version=1"} {
		_, err = h.db.ExecContext(t.Context(), q)
		require.NoError(t, err)
	}
	require.NoError(t, h.db.Close())
	h, err = openHistory(t.Context(), home)
	require.NoError(t, err)
	defer h.db.Close()
	r := makeRecorder()
	r.history.Store(h)
	var batch []logRecord
	for range 20 {
		record, ok := signalRecord(t.Context(), signals.ToolEnded{Class: signals.ToolBrowser, Outcome: signals.OutcomeFailed, Duration: time.Second, Error: signals.ErrUnknown})
		require.True(t, ok)
		batch = append(batch, record)
	}
	require.NoError(t, h.write(t.Context(), now, batch))
	snap, err := r.Overview(t.Context(), "1h")
	require.NoError(t, err)
	require.Equal(t, int64(15), snap.Measured.Input)
	require.Len(t, snap.Tools, 1)
	require.Equal(t, int64(20), snap.Tools[0].Failed)
	require.NotNil(t, snap.Tools[0].P95)
	require.Equal(t, signals.ToolBrowser, snap.Tools[0].Class)
}

func TestBrowserSnapshotAndSupport(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := makeRecorder()
	home := t.TempDir()
	h, err := openHistory(ctx, home)
	require.NoError(t, err)
	now := time.Now().UTC()
	event := signals.BrowserEnded{Driver: signals.BrowserChrome, Action: signals.BrowserRead, Duration: time.Second, Outcome: signals.OutcomeSuccess, Partial: true}
	first, ok := signalRecord(ctx, event)
	require.True(t, ok)
	event.Partial = false
	event.Stale = true
	event.Outcome = signals.OutcomeFailed
	second, ok := signalRecord(ctx, event)
	require.True(t, ok)
	event.Action = "marker-site"
	_, ok = signalRecord(ctx, event)
	require.False(t, ok)
	require.NotContains(t, string(SanitizeLogLine([]byte(`{"event":"browser.ended","browser_driver":"chrome","browser_action":"marker-site","value":"marker"}`))), "marker")
	require.NoError(t, h.write(ctx, now, []logRecord{first, first, second}))
	require.NoError(t, h.db.Close())
	h, err = openHistory(ctx, home)
	require.NoError(t, err)
	defer h.db.Close()
	r.history.Store(h)
	snap, err := r.Overview(ctx, "24h")
	require.NoError(t, err)
	require.Len(t, snap.Browser, 1)
	row := snap.Browser[0]
	require.Equal(t, int64(2), row.Ended)
	require.Equal(t, int64(1), row.Success)
	require.Equal(t, int64(1), row.Partial)
	require.Equal(t, int64(1), row.Stale)
	require.Equal(t, uint64(2), row.Samples)
	require.Empty(t, snap.Tools)
	report, err := r.SupportPreview(ctx, "24h")
	require.NoError(t, err)
	require.Contains(t, report, "browser_action")
	require.NotContains(t, report, "marker")
}

func TestIdleMinuteCoverageAcrossRestartAndPurge(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	ctx := t.Context()
	h, err := openHistory(ctx, home)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	// The backwards jump invalidates the -1 sample. Do not fill that gap
	// when the clock catches up. Duplicate commits at -4 count once.
	for _, delta := range []int{-4, -4, -1, -2, 0} {
		require.NoError(t, h.write(ctx, now.Add(time.Duration(delta)*time.Minute), nil))
	}
	require.NoError(t, h.db.Close())
	h, err = openHistory(ctx, home)
	require.NoError(t, err)
	defer h.db.Close()
	r := makeRecorder()
	r.history.Store(h)
	for _, window := range []string{"1h", "24h", "7d", "30d"} {
		s, err := r.Overview(ctx, window)
		require.NoError(t, err)
		require.True(t, s.Partial)
		require.Equal(t, 3, s.Coverage.Sampled)
		require.GreaterOrEqual(t, s.Coverage.Minutes, 60)
		require.Zero(t, s.Runs.Ended)
		var total, sampled int
		for _, p := range s.Points {
			require.False(t, p.Observed)
			require.LessOrEqual(t, p.Coverage.Sampled, p.Coverage.Minutes)
			total += p.Coverage.Minutes
			sampled += p.Coverage.Sampled
		}
		require.Equal(t, s.Coverage, RecordingCoverage{Minutes: total, Sampled: sampled})
	}
	require.NoError(t, h.change(ctx, now, 0, false, true))
	require.NoError(t, h.write(ctx, now, nil))
	s, err := r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.Equal(t, 1, s.Coverage.Sampled)
	require.NoError(t, h.change(ctx, now.Add(25*time.Hour), 1, false, false))
	s, err = r.Overview(ctx, "7d")
	require.NoError(t, err)
	require.Zero(t, s.Coverage.Sampled)
}

func TestCoverageUpgradeDoesNotInventSamples(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	h, err := openHistory(ctx, home)
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, h.write(ctx, now, []logRecord{historyFixture(t, now)}))
	for _, q := range []string{"DROP TABLE estimate", "DROP TABLE coverage", "PRAGMA user_version=3"} {
		_, err = h.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	require.NoError(t, h.db.Close())
	h, err = openHistory(ctx, home)
	require.NoError(t, err)
	defer h.db.Close()
	r := makeRecorder()
	r.history.Store(h)
	s, err := r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.NotNil(t, s.Latest)
	require.Zero(t, s.Coverage.Sampled)
	require.True(t, s.Partial)
}

func TestSnapshotLifecycleAcrossBuckets(t *testing.T) {
	t.Parallel()
	r := makeRecorder()
	ctx := t.Context()
	snap, err := r.Overview(ctx, "24h")
	require.NoError(t, err)
	require.Nil(t, snap.Lifecycle)
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	r.history.Store(h)
	now := time.Now().UTC()
	events := []signals.Event{
		signals.LaunchStarted{}, signals.LaunchEnded{Outcome: signals.OutcomeSuccess, Duration: 2 * time.Second},
		signals.LaunchStarted{}, signals.LaunchEnded{Outcome: signals.OutcomeFailed, Error: signals.ErrInternal, Duration: 6 * time.Second},
		signals.WindowHidden{}, signals.WindowShown{}, signals.WindowShown{}, signals.TrayUnavailable{},
		signals.LaunchForwarded{}, signals.ShutdownStarted{}, signals.SleepStarted{}, signals.WakeObserved{},
	}
	var batch []logRecord
	for _, event := range events {
		record, ok := signalRecord(ctx, event)
		require.True(t, ok)
		record.Time = now.Add(-3 * time.Hour)
		batch = append(batch, record, record)
	}
	require.NoError(t, h.write(ctx, now, batch))
	for _, window := range []string{"24h", "7d"} {
		snap, err = r.Overview(ctx, window)
		require.NoError(t, err)
		require.NotNil(t, snap.Lifecycle)
		app := snap.Lifecycle
		require.EqualValues(t, 2, app.Starts)
		require.EqualValues(t, 1, app.Startup.Samples)
		require.Nil(t, app.Startup.Median, "one launch cannot establish a median")
		require.EqualValues(t, 1, app.Launches.Success)
		require.EqualValues(t, 1, app.Launches.Failed)
		require.EqualValues(t, 1, app.Hides)
		require.EqualValues(t, 2, app.Shows)
		require.EqualValues(t, 1, app.Handoffs)
		require.EqualValues(t, 1, app.TrayFailures)
		require.EqualValues(t, 1, app.ShutdownsStarted)
		require.EqualValues(t, 1, app.Sleeps)
		require.EqualValues(t, 1, app.Wakes)
	}
	snap, err = r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.Nil(t, snap.Lifecycle)
}
