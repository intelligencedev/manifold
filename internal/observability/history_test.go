package observability

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func historyFixture(t testing.TB, at time.Time) logRecord {
	t.Helper()
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "private-project", Operation: signals.OperationChat}.ChildSpan())
	record, ok := signalRecord(ctx, signals.AttemptEnded{
		Attempt: signals.AttemptRef{Call: signals.NewID("call"), Try: 1, Provider: signals.ProviderGoogle, Model: "private-model", Slot: signals.SlotPrimary, Billing: signals.BillingUnknown},
		Outcome: signals.OutcomeSuccess, Duration: time.Second,
		Usage: signals.Usage{State: signals.UsageMeasured, Input: 15, Output: 5, Cached: 2},
	})
	require.True(t, ok)
	record.Time = at
	return record
}

func TestHistoryReplayAndRetention(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	now := time.Now().UTC().Truncate(time.Hour)
	rec := historyFixture(t, now)
	h, err := openHistory(t.Context(), home)
	require.NoError(t, err)
	require.NoError(t, h.write(t.Context(), now, []logRecord{rec, rec}))
	require.NoError(t, h.db.Close())
	path := filepath.Join(home, "diagnostics", "events.sqlite")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-project")
	require.NotContains(t, string(raw), "private-model")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}
	h, err = openHistory(t.Context(), home)
	require.NoError(t, err)
	defer h.db.Close()
	rec.EventID = signals.NewID("ev")
	require.NoError(t, h.write(t.Context(), now, []logRecord{rec}))
	check := func(query string, want int) {
		t.Helper()
		var got int
		require.NoError(t, h.db.QueryRowContext(t.Context(), query).Scan(&got))
		require.Equal(t, want, got, query)
	}
	check("SELECT count(*) FROM detail", 1)
	check("SELECT sum(n) FROM bucket", 1)
	check("SELECT sum(input) FROM bucket", 15)
	check("SELECT sum(cached) FROM bucket", 2)
	check("SELECT count(*) FROM bucket WHERE resolution=60", 1)
	require.NoError(t, h.write(t.Context(), now.Add(4*24*time.Hour), nil))
	check("SELECT count(*) FROM bucket WHERE resolution=60", 0)
	check("SELECT sum(n) FROM bucket WHERE resolution=3600", 1)
	check("SELECT count(*) FROM detail", 1)
	check("SELECT count(*) FROM span", 0)
	require.NoError(t, h.write(t.Context(), now.Add(8*24*time.Hour), nil))
	check("SELECT count(*) FROM detail", 0)
	check("SELECT count(*) FROM receipt", 1)
	require.NoError(t, h.write(t.Context(), now.Add(31*24*time.Hour), nil))
	check("SELECT count(*) FROM receipt", 0)
	check("SELECT count(*) FROM bucket", 0)
}

func TestHistoryRejectsForeignFilesAndCancellation(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, "diagnostics")
	require.NoError(t, os.Mkdir(dir, 0700))
	path := filepath.Join(dir, "events.sqlite")
	require.NoError(t, os.WriteFile(path, []byte("unrelated file"), 0600))
	_, err := openHistory(t.Context(), home)
	require.Error(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "unrelated file", string(data))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = openHistory(ctx, t.TempDir())
	require.ErrorIs(t, err, context.Canceled)
}

func TestDesktopRecorderFlushesOnShutdown(t *testing.T) {
	home := t.TempDir()
	resetLoggerGlobals(t, io.Discard)
	r := NewDesktopRecorder(home)
	for range 65 {
		r.Record(t.Context(), signals.LaunchStarted{})
	}
	require.NoError(t, r.Shutdown(t.Context()))
	require.Zero(t, r.Dropped())
	h, err := openHistory(t.Context(), home)
	require.NoError(t, err)
	defer h.db.Close()
	var n int
	require.NoError(t, h.db.QueryRowContext(t.Context(), "SELECT count(*) FROM detail").Scan(&n))
	require.Equal(t, 65, n)
}

func TestDesktopRecorderFallsBackWithoutTouchingChat(t *testing.T) {
	home := t.TempDir()
	resetLoggerGlobals(t, io.Discard)
	chat := filepath.Join(home, "manifold.db")
	require.NoError(t, os.WriteFile(chat, []byte("private chat"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(home, "diagnostics"), []byte("unavailable"), 0600))
	r := NewDesktopRecorder(home)
	for range 150 {
		r.Record(t.Context(), signals.LaunchStarted{})
	}
	require.NoError(t, r.Shutdown(t.Context()))
	require.True(t, r.degraded.Load())
	require.Len(t, r.recent, 128)
	data, err := os.ReadFile(chat)
	require.NoError(t, err)
	require.Equal(t, "private chat", string(data))
}

func TestStoragePressureShedsSpansBeforeSummaries(t *testing.T) {
	t.Parallel()
	h, err := openHistory(t.Context(), t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	now := time.Now().UTC()
	require.NoError(t, h.write(t.Context(), now, []logRecord{historyFixture(t, now)}))
	tx, err := h.db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	evicted, err := relievePressure(t.Context(), tx, 1, 0)
	require.NoError(t, err)
	require.True(t, evicted)
	var spans, details, count int
	require.NoError(t, tx.QueryRowContext(t.Context(), "SELECT (SELECT count(*) FROM span),(SELECT count(*) FROM detail),sum(n) FROM bucket").Scan(&spans, &details, &count))
	require.Zero(t, spans)
	require.Equal(t, 1, details)
	require.Equal(t, 1, count)
}
