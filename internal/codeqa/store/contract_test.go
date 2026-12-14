package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/codeqa"
	sqlitep "manifold/internal/persistence/sqlite"
)

func TestStoresListTheOwnersNewestRuns(t *testing.T) {
	t.Parallel()
	db, err := sqlitep.Open(t.Context(), sqlitep.Config{Path: t.TempDir() + "/codeqa.db", WAL: true, BusyTimeoutMs: 10000, MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for name, store := range map[string]CodeQAStore{"memory": NewMemoryStore(), "sqlite": NewSQLiteStore(db)} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Init(ctx))
			at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
			for _, run := range []struct {
				owner  int64
				id     string
				offset time.Duration
			}{{1, "middle", time.Hour}, {1, "oldest", 0}, {1, "newest", 2 * time.Hour}, {2, "foreign", 3 * time.Hour}} {
				require.NoError(t, store.Save(ctx, run.owner, codeqa.RunResult{RunID: run.id, Status: codeqa.StatusRunning, StartedAt: at.Add(run.offset)}))
			}
			ids := func(limit int) []string {
				t.Helper()
				runs, err := store.List(ctx, 1, limit)
				require.NoError(t, err)
				var out []string
				for _, run := range runs {
					out = append(out, run.RunID)
				}
				return out
			}
			require.Equal(t, []string{"newest", "middle", "oldest"}, ids(0))
			require.Equal(t, []string{"newest", "middle"}, ids(2))
			_, ok, err := store.Get(ctx, 1, "foreign")
			require.NoError(t, err)
			require.False(t, ok, "another owner's run stays hidden")
		})
	}
}
