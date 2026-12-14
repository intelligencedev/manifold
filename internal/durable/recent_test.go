package durable

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRecentCompletions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	defer db.Close()
	require.NoError(t, store.Init(ctx))
	at := time.Now().UTC().Add(-time.Minute)
	_, err := db.ExecContext(ctx, `WITH RECURSIVE seq(n) AS(VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<270)
 INSERT INTO durable_tasks (id,queue,name,user_id,status,attempt,created_at,updated_at,available_at,completed_at)
 SELECT printf('task_%03d',n),'chat','test',0,'failed',2,?,?,?,? FROM seq`, at.Add(-time.Second), at, at, at)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE durable_tasks SET parent_task_id='task_001' WHERE id='task_270'")
	require.NoError(t, err)
	recent, err := store.RecentCompletions(ctx, 0, "chat", "test", at)
	require.NoError(t, err)
	require.Len(t, recent, 256)
	require.Equal(t, "task_269", recent[0].ID)
	require.Equal(t, "task_014", recent[255].ID)
	require.Equal(t, 2, recent[0].Attempt)
	require.Equal(t, TaskStatusFailed, recent[0].Status)
	require.Equal(t, time.Second, recent[0].CompletedAt.Sub(recent[0].CreatedAt))
	for _, tc := range []struct {
		uid         int64
		queue, name string
		since       time.Time
	}{
		{1, "chat", "test", at}, {0, "chat", "other", at}, {0, "other", "test", at}, {0, "chat", "test", at.Add(time.Second)},
	} {
		got, err := store.RecentCompletions(ctx, tc.uid, tc.queue, tc.name, tc.since)
		require.NoError(t, err)
		require.Empty(t, got)
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	_, err = store.RecentCompletions(stop, 0, "chat", "test", at)
	require.ErrorIs(t, err, context.Canceled)
}
