package observability

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The child owns only the throwaway database. Exit without SQLite cleanup,
// after forcing dirty pages out of the cache but before committing them.
func TestInterruptedHistoryTransaction(t *testing.T) {
	const child = "MANIFOLD_HISTORY_TEST_CHILD"
	const interrupted = 37
	ctx := t.Context()
	if os.Getenv(child) == "1" {
		dir, err := os.Getwd()
		require.NoError(t, err)
		// Require an empty, parent-created subdirectory before creating any file.
		home := filepath.Join(dir, "fixture")
		require.NoError(t, os.Mkdir(home, 0700))
		h, err := openHistory(ctx, home)
		require.NoError(t, err)
		now := time.Now().UTC()
		require.NoError(t, h.write(ctx, now, []logRecord{historyFixture(t, now)}))
		_, err = h.db.ExecContext(ctx, "PRAGMA cache_size=3")
		require.NoError(t, err)
		tx, err := h.db.BeginTx(ctx, nil)
		require.NoError(t, err)
		for range 64 {
			require.NoError(t, storeRecord(ctx, tx, now, historyFixture(t, now), 30, false))
		}
		journal, err := os.Stat(h.path + "-journal")
		require.NoError(t, err)
		require.Positive(t, journal.Size())
		os.Exit(interrupted)
	}
	t.Parallel()
	binary, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestInterruptedHistoryTransaction$")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), child+"=1")
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.True(t, errors.As(err, &exit), "%s", output)
	require.Equal(t, interrupted, exit.ExitCode(), "%s", output)
	h, err := openHistory(ctx, filepath.Join(cmd.Dir, "fixture"))
	require.NoError(t, err)
	defer h.db.Close()
	var integrity string
	require.NoError(t, h.db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&integrity))
	require.Equal(t, "ok", integrity)
	now := time.Now().UTC()
	next := historyFixture(t, now)
	require.NoError(t, h.write(ctx, now, []logRecord{next, next}))
	var detail, receipts, n int
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM detail),(SELECT count(*) FROM receipt),sum(n) FROM bucket").Scan(&detail, &receipts, &n))
	require.Equal(t, 2, n)
	require.Equal(t, n, detail)
	require.Equal(t, n, receipts)
}

// Run with -benchtime=1x. Exercise the real byte ceiling and writer-sized
// batches, with distinct fact keys and mixed currencies in a one-hour burst.
func BenchmarkHistoryCapacity(b *testing.B) {
	ctx := b.Context()
	for b.Loop() {
		h, err := openHistory(ctx, b.TempDir())
		require.NoError(b, err)
		now := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
		const records = 98304
		batch := make([]logRecord, 32)
		evictions := 0
		for i := 0; i < records; i += len(batch) {
			for j := range batch {
				item := historyFixture(b, now.Add(-time.Duration((i+j)/2048)*time.Minute))
				currency := "USD"
				if j%2 == 1 {
					currency = "EUR"
				}
				item.charge = charge{currency, 0.01}
				batch[j] = item
			}
			require.NoError(b, h.write(ctx, now, batch), "after %d records and %d eviction batches", i, evictions)
			if h.evicted {
				evictions++
			}
		}
		r := makeRecorder()
		r.history.Store(h)
		s, err := r.Overview(ctx, "24h")
		require.NoError(b, err)
		require.EqualValues(b, records, s.Measured.Attempts)
		require.Len(b, s.Estimates, 2)
		for _, v := range s.Estimates {
			require.EqualValues(b, records/2, v.Priced)
			require.InDelta(b, float64(records)/200, v.Amount, 1e-5)
		}
		require.Positive(b, evictions)
		require.LessOrEqual(b, s.Bytes, int64(historyBytes))
		b.ReportMetric(float64(s.Bytes)/(1024*1024), "MiB")
		b.ReportMetric(float64(evictions), "eviction-batches")
		require.NoError(b, h.db.Close())
	}
}

func TestPressureMakesProgressWhenSpansAreReplaced(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	h, err := openHistory(ctx, t.TempDir())
	require.NoError(t, err)
	defer h.db.Close()
	now := time.Now().UTC()
	older := historyFixture(t, now.Add(-4*24*time.Hour))
	recent := historyFixture(t, now)
	require.NoError(t, h.write(ctx, now, []logRecord{older, recent}))
	tx, err := h.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	evicted, err := relievePressure(ctx, tx, 1, 1)
	require.NoError(t, err)
	require.True(t, evicted)
	var count, receipts, details int
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT sum(n),(SELECT count(*) FROM receipt),(SELECT count(*) FROM detail) FROM bucket").Scan(&count, &receipts, &details))
	require.Equal(t, 2, count)
	require.Equal(t, 2, receipts)
	require.Zero(t, details)
}
