package observability

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestHistoryControlsAreOrderedAndDurable(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	home := t.TempDir()
	chat := filepath.Join(home, "manifold.db")
	require.NoError(t, os.WriteFile(chat, []byte("untouched"), 0600))
	ctx := t.Context()
	r := NewDesktopRecorder(home)
	defer r.Shutdown(context.Background())
	r.Record(ctx, signals.LaunchStarted{})
	status, err := r.History(ctx, "status", 0, false)
	require.NoError(t, err)
	require.True(t, status.Available)
	require.Positive(t, status.Bytes)
	require.Equal(t, 30, status.Days)
	require.Equal(t, int64(1), status.Events)
	_, err = r.History(ctx, "update", 31, false)
	require.ErrorIs(t, err, ErrQuery)
	status, err = r.History(ctx, "update", 1, true)
	require.NoError(t, err)
	require.True(t, status.Paused)
	r.Record(ctx, signals.LaunchStarted{})
	require.NoError(t, r.Shutdown(ctx))
	_, err = r.History(ctx, "clear", 0, false)
	require.Error(t, err)
	reopened := NewDesktopRecorder(home)
	defer reopened.Shutdown(context.Background())
	status, err = reopened.History(ctx, "status", 0, false)
	require.NoError(t, err)
	require.Equal(t, 1, status.Days)
	require.True(t, status.Paused)
	require.Equal(t, int64(1), status.Events)
	require.Equal(t, int64(2), status.Observations)
	_, err = reopened.History(ctx, "update", 7, false)
	require.NoError(t, err)
	for range 40 {
		reopened.Record(ctx, signals.LaunchStarted{})
	}
	status, err = reopened.History(ctx, "clear", 0, false)
	require.NoError(t, err)
	require.Zero(t, status.Events)
	require.Zero(t, status.Observations)
	require.Equal(t, 7, status.Days)
	page, err := reopened.Events(ctx, EventQuery{Window: "1h", Limit: 10})
	require.NoError(t, err)
	require.Empty(t, page.Events)
	reopened.Record(ctx, signals.LaunchStarted{})
	status, err = reopened.History(ctx, "status", 0, false)
	require.NoError(t, err)
	require.Equal(t, int64(1), status.Events)
	raw, err := os.ReadFile(chat)
	require.NoError(t, err)
	require.Equal(t, "untouched", string(raw))
}

func TestShortenHistoryDropsExpiredDetailAndReceipts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	now := time.Now().UTC()
	old := historyFixture(t, now.Add(-52*time.Hour))
	fresh := historyFixture(t, now)
	require.NoError(t, h.write(ctx, now, []logRecord{old, fresh}))
	require.NoError(t, h.change(ctx, now, 1, false, false))
	require.NoError(t, h.write(ctx, now, []logRecord{old, fresh}))
	for _, table := range []string{"span", "detail", "receipt", "bucket"} {
		var count int
		require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count))
		require.Equal(t, 1, count, table)
	}
}

func TestRetryHistoryAfterAccessRestored(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	home := t.TempDir()
	path := filepath.Join(home, "diagnostics")
	require.NoError(t, os.WriteFile(path, []byte("foreign"), 0600))
	ctx := t.Context()
	r := NewDesktopRecorder(home)
	defer r.Shutdown(context.Background())
	r.Record(ctx, signals.LaunchStarted{})
	status, err := r.History(ctx, "status", 0, false)
	require.NoError(t, err)
	require.False(t, status.Available)
	_, err = r.History(ctx, "clear", 0, false)
	require.Error(t, err)
	require.NoError(t, os.Rename(path, path+".saved"))
	status, err = r.History(ctx, "retry", 0, false)
	require.NoError(t, err)
	require.True(t, status.Available)
	require.Equal(t, int64(1), status.Observations)
	require.Equal(t, int64(1), status.Events)
	require.Empty(t, r.recent)
	_, err = r.History(ctx, "clear", 0, false)
	require.NoError(t, err)
	require.Empty(t, r.recent)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = r.History(cancelled, "clear", 0, false)
	require.ErrorIs(t, err, context.Canceled)
	_, err = r.History(ctx, "unknown", 0, false)
	require.ErrorIs(t, err, ErrQuery)
}

func TestRetentionMigrationAndCorruptPolicy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	h, err := openHistory(ctx, home)
	require.NoError(t, err)
	for _, q := range []string{"DROP TABLE estimate", "DROP TABLE coverage", "DROP TABLE retention", "PRAGMA user_version=2"} {
		_, err = h.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	require.NoError(t, h.db.Close())
	h, err = openHistory(ctx, home)
	require.NoError(t, err)
	require.Equal(t, 30, h.days)
	_, err = h.db.ExecContext(ctx, "DELETE FROM retention")
	require.NoError(t, err)
	require.NoError(t, h.db.Close())
	_, err = openHistory(ctx, home)
	require.Error(t, err)
}

func TestFailedBatchRecoversOnceAfterWritesResume(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	r := makeRecorder()
	r.history.Store(h)
	item := historyFixture(t, time.Now().UTC())
	set := func(q string) {
		t.Helper()
		_, err := h.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	set("PRAGMA query_only=ON")
	r.persist(h, []logRecord{item})
	require.True(t, r.degraded.Load())
	require.Len(t, r.recent, 1)
	set("PRAGMA query_only=OFF")
	r.persist(h, []logRecord{historyFixture(t, time.Now().UTC())})
	r.persist(h, []logRecord{item})
	page, err := r.Events(ctx, EventQuery{Window: "1h", Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Events, 2)
	require.Empty(t, r.recent)
	snapshot, err := r.Overview(ctx, "1h")
	require.NoError(t, err)
	require.Equal(t, int64(2), snapshot.Measured.Attempts)
	require.NoError(t, h.change(ctx, time.Now(), 7, true, false))
	set("PRAGMA query_only=ON")
	r.persist(h, []logRecord{historyFixture(t, time.Now().UTC())})
	require.Empty(t, r.recent)
	require.Equal(t, uint64(1), r.Dropped())
}
