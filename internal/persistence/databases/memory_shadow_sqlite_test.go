package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/persistence"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestShadowWriteRecoveryAndFencing(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "shadow.db")
	open := func() (*sql.DB, *sqliteEvolvingMemoryStore) {
		db, err := sqlitep.Open(ctx, sqlitep.Config{Path: path, WAL: true, MaxOpenConns: 2, BusyTimeoutMs: 1000})
		require.NoError(t, err)
		require.NoError(t, NewSQLiteChatStore(db).Init(ctx))
		store := NewSQLiteEvolvingMemoryStore(db).(*sqliteEvolvingMemoryStore)
		require.NoError(t, store.EnableShadowWrites(ctx))
		return db, store
	}
	db, store := open()
	chat := NewSQLiteChatStore(db)
	session := uuid.NewString()
	_, err := chat.EnsureSessionKind(ctx, nil, session, "pilot", persistence.ChatSessionKindChat)
	require.NoError(t, err)
	source := memory.OutcomeSource{ProjectID: "pilot", UserMessageID: uuid.NewString(), AssistantID: uuid.NewString(), RunID: "r1"}
	entry := &memory.MemoryEntry{ID: uuid.NewString(), Input: "user input", Output: "assistant reply", Summary: "lesson", Scope: memory.MemoryScopeSession, CreatedAt: time.Now().UTC(), StructuredFeedback: &memory.StructuredFeedback{Source: source, AssessmentVersion: 1}}
	entries := []*memory.MemoryEntry{entry}
	now := time.Now()
	save := func() { require.NoError(t, store.Upsert(ctx, 0, session, entries)) }
	claim := func(at time.Time) *ShadowWriteJob {
		j, err := store.ClaimShadowWrite(ctx, at, time.Second)
		require.NoError(t, err)
		return j
	}
	save()
	require.Nil(t, claim(now), "wait for the chat turn to become durable")
	require.NoError(t, chat.AppendMessages(ctx, nil, session, []persistence.ChatMessage{
		{ID: source.UserMessageID, Role: "user", ProjectID: "pilot", Content: entry.Input, CreatedAt: now},
		{ID: source.AssistantID, Role: "assistant", ProjectID: "pilot", Content: entry.Output, CreatedAt: now},
	}, "", ""))
	first := claim(now)
	require.NotNil(t, first)
	require.Equal(t, entry.Output, first.Reply)
	require.NoError(t, db.Close()) // Simulate loss after claim, before saving an answer.
	db, store = open()
	defer db.Close()
	chat = NewSQLiteChatStore(db)
	require.Nil(t, claim(now), "an outstanding lease cannot be stolen")
	second := claim(now.Add(2 * time.Second))
	require.NotNil(t, second)
	require.Equal(t, first.Revision, second.Revision)
	require.NotEqual(t, first.Lease, second.Lease)
	result := json.RawMessage(`{"shadow":"finished"}`)
	finish := func(job *ShadowWriteJob) bool {
		ok, err := store.FinishShadowWrite(ctx, job, result)
		require.NoError(t, err)
		return ok
	}
	require.False(t, finish(first), "late response from crashed worker")
	require.NoError(t, store.RetryShadowWrite(ctx, first, now))
	require.True(t, finish(second))
	require.False(t, finish(second), "replayed commit")
	require.NoError(t, store.Save(ctx, 0, session, entries))
	save()
	require.Nil(t, claim(now.Add(time.Hour)), "identical source does not re-enqueue")
	var total, done int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*),count(result) FROM memory_shadow_jobs`).Scan(&total, &done))
	require.Equal(t, 1, total)
	require.Equal(t, 1, done)
	entry.Summary = "updated lesson"
	save()
	third := claim(now)
	require.NotNil(t, third)
	require.NotEqual(t, first.Revision, third.Revision)
	entry.Summary = "updated again during inference"
	save()
	require.False(t, finish(third))
	fourth := claim(now)
	require.NotNil(t, fourth)
	require.NoError(t, chat.DeleteSession(ctx, nil, session))
	require.False(t, finish(fourth))
	save() // A late episode persistence cannot make the deleted source visible.
	require.Nil(t, claim(now.Add(time.Hour)))
}

func TestShadowEnqueueRollsBackWithEpisode(t *testing.T) {
	db := openTestSQLite(t)
	ctx := t.Context()
	require.NoError(t, NewSQLiteChatStore(db).Init(ctx))
	s := NewSQLiteEvolvingMemoryStore(db).(*sqliteEvolvingMemoryStore)
	require.NoError(t, s.EnableShadowWrites(ctx))
	_, err := NewSQLiteChatStore(db).EnsureSessionKind(ctx, nil, "s", "pilot", persistence.ChatSessionKindChat)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE TRIGGER simulate_queue_failure BEFORE INSERT ON memory_shadow_jobs BEGIN SELECT RAISE(ABORT,'interrupted transaction');END`)
	require.NoError(t, err)
	entry := &memory.MemoryEntry{ID: uuid.NewString(), StructuredFeedback: &memory.StructuredFeedback{AssessmentVersion: 1, Source: memory.OutcomeSource{AssistantID: "a", UserMessageID: "u", RunID: "r"}}}
	require.Error(t, s.Upsert(ctx, 0, "s", []*memory.MemoryEntry{entry}))
	for _, query := range []string{"SELECT count(*) FROM evolving_memories", "SELECT count(*) FROM memory_shadow_jobs"} {
		var n int
		require.NoError(t, db.QueryRowContext(context.Background(), query).Scan(&n))
		require.Zero(t, n)
	}
}
