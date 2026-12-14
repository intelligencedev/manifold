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
	checkExpiredShadowLease(t, store)
	now = time.Now()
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

func TestFeedbackLease(t *testing.T) {
	ctx := t.Context()
	db := openTestSQLite(t)
	chat := NewSQLiteChatStore(db).(*sqliteChatStore)
	q := chat.FeedbackShadowQueue()
	require.NoError(t, q.EnableShadowWrites(ctx))
	_, err := chat.EnsureSession(ctx, nil, "one", "Birch")
	require.NoError(t, err)
	_, err = chat.SetSessionProject(ctx, nil, "one", "project")
	require.NoError(t, err)
	now := time.Now().Add(-time.Minute)
	for i, m := range []persistence.ChatMessage{
		{ID: "fact", Role: "user", Content: "Project fact: gate is amber."},
		{ID: "reply", Role: "assistant", Content: "The gate is amber."},
		{ID: "follow", Role: "user", Content: "That was wrong."},
	} {
		m.ProjectID = "project"
		m.CreatedAt = now.Add(time.Duration(i) * time.Millisecond)
		require.NoError(t, chat.AppendMessages(ctx, nil, "one", []persistence.ChatMessage{m}, "", ""))
	}
	checkExpiredShadowLease(t, q)
}

func checkExpiredShadowLease(t *testing.T, q ShadowWriteQueue) {
	t.Helper()
	ctx := t.Context()
	now := time.Now()
	expired, err := q.ClaimShadowWrite(ctx, now.Add(-time.Minute), time.Second)
	require.NoError(t, err)
	require.NotNil(t, expired)
	result := json.RawMessage(`{"shadow":"late"}`)
	ok, err := q.FinishShadowWrite(ctx, expired, result)
	require.NoError(t, err)
	require.False(t, ok, "expired lease without competing consumer")
	require.NoError(t, q.RetryShadowWrite(ctx, expired, now.Add(time.Hour)))
	fresh, err := q.ClaimShadowWrite(ctx, now, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, fresh, "stale retry must not postpone a new attempt")
	require.NoError(t, q.RetryShadowWrite(ctx, fresh, now))
	fresh.Lease = ""
	ok, err = q.FinishShadowWrite(ctx, fresh, result)
	require.NoError(t, err)
	require.False(t, ok)
	for _, duration := range []time.Duration{0, -time.Second, time.Microsecond} {
		_, err = q.ClaimShadowWrite(ctx, now, duration)
		require.Error(t, err)
	}
}
