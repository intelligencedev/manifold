package databases

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"manifold/internal/persistence"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/stretchr/testify/require"
)

func chatFixture(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := driver.Open(path)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestChatUpgradeAndInterruptedWrite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	db := chatFixture(t, path)
	_, err := db.ExecContext(ctx, `
 CREATE TABLE chat_messages(id TEXT PRIMARY KEY,session_id TEXT NOT NULL,role TEXT NOT NULL,content TEXT NOT NULL,created_at DATETIME NOT NULL);
 INSERT INTO chat_messages VALUES('legacy','s','assistant','before','2025-10-08 12:15:00');
 `)
	require.NoError(t, err)
	store := NewSQLiteChatStore(db)
	require.NoError(t, store.Init(ctx))
	_, err = store.EnsureSession(ctx, nil, "s", "session")
	require.NoError(t, err)
	n := int64(35)
	next := persistence.ChatMessage{ID: "next", Role: "assistant", Content: "after", DurationMs: &n, ProjectID: "one", CreatedAt: time.Date(2025, 10, 8, 12, 16, 0, 78, time.UTC)}
	require.NoError(t, store.AppendMessagesOnce(ctx, nil, "s", []persistence.ChatMessage{next}, "after", "m"))
	_, err = db.ExecContext(ctx, `CREATE TRIGGER stop_update BEFORE UPDATE ON chat_sessions BEGIN SELECT RAISE(ABORT, 'interrupted'); END`)
	require.NoError(t, err)
	require.Error(t, store.AppendMessagesOnce(ctx, nil, "s", []persistence.ChatMessage{{ID: "uncommitted", Role: "assistant", Content: "interrupted"}}, "bad", "other"))
	require.NoError(t, db.Close())
	db = chatFixture(t, path)
	store = NewSQLiteChatStore(db)
	for range 2 {
		require.NoError(t, store.Init(ctx))
	}
	rows, err := store.ListMessages(ctx, nil, "s", 0)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "before", rows[0].Content)
	require.Nil(t, rows[0].DurationMs)
	require.Empty(t, rows[0].ProjectID)
	next.SessionID = "s"
	require.Equal(t, next, rows[1])
	session, err := store.GetSession(ctx, nil, "s")
	require.NoError(t, err)
	require.Nil(t, session.UserID)
	require.Equal(t, "after", session.LastMessagePreview)
}

func BenchmarkRepeatChatInit(b *testing.B) {
	db := chatFixture(b, filepath.Join(b.TempDir(), "reopen.sqlite"))
	store := NewSQLiteChatStore(db)
	require.NoError(b, store.Init(b.Context()))
	b.ReportAllocs()
	for b.Loop() {
		if err := store.Init(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
}

func TestActivityStoreContract(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"memory", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			ctx := t.Context()
			store := NewMemorySpecialistActivityStore()
			if backend == "sqlite" {
				db := openTestSQLite(t)
				_, err := NewSQLiteChatStore(db).EnsureSession(ctx, nil, "s", "activity")
				require.NoError(t, err)
				store = NewSQLiteSpecialistActivityStore(db)
			}
			require.NoError(t, store.Init(ctx))
			now := time.Date(2026, 1, 1, 1, 2, 3, 111, time.UTC)
			row := persistence.SpecialistActivityRecord{ID: "run:call", SessionID: "s", RunID: "run", CallID: "call", Agent: "editor", StartedAt: now, UpdatedAt: now, Status: "running"}
			for _, status := range []string{"running", "done"} {
				row.Status = status
				require.NoError(t, store.UpsertSessionActivities(ctx, nil, "s", []persistence.SpecialistActivityRecord{row}))
			}
			got, err := store.ListSessionActivities(ctx, nil, "s")
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Nil(t, got[0].UserID)
			require.Equal(t, "done", got[0].Status)
			require.True(t, now.Equal(got[0].StartedAt))
			require.NoError(t, store.DeleteRunActivities(ctx, nil, "s", "run"))
			got, err = store.ListSessionActivities(ctx, nil, "s")
			require.NoError(t, err)
			require.Empty(t, got)
		})
	}
}
