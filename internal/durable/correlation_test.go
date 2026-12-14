package durable

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
)

func TestQueueCorrelationSurvivesReopen(t *testing.T) {
	eachReopenableStore(t, func(t *testing.T, s Store, reopen func() Store) {
		ctx := t.Context()
		headers := map[string]any{"_manifold_trace": "untrusted", "ordinary": "kept"}
		client := NewClient(s)
		root, err := client.Spawn(ctx, SpawnRequest{Name: "root", UserID: contractUser, Headers: headers})
		require.NoError(t, err)
		task, first := claimDefault(t, s, "one")
		runCtx := WithTaskContext(ctx, TaskContext{Task: task, Run: first, Store: s, Client: client})
		c := signals.CorrelationFrom(runCtx)
		require.Equal(t, root.TaskID, c.RunID)
		require.NotEmpty(t, c.TraceID)
		c.Operation = signals.OperationChat
		runCtx = signals.WithCorrelation(runCtx, c)
		child, err := SpawnChild(runCtx, "nested", SpawnRequest{Name: "child", Headers: headers})
		require.NoError(t, err)
		require.Equal(t, "untrusted", headers["_manifold_trace"])
		require.NoError(t, s.CompleteTask(ctx, task.ID, first.ID, nil))
		s = reopen()
		next, r := claimDefault(t, s, "two")
		require.Equal(t, child.TaskID, next.ID)
		require.Equal(t, "kept", next.Headers["ordinary"])
		childCtx := WithTaskContext(ctx, TaskContext{Task: next, Run: r, Store: s})
		cc := signals.CorrelationFrom(childCtx)
		require.Equal(t, c.RunID, cc.RunID)
		require.Equal(t, c.Operation, cc.Operation)
		require.NotEqual(t, c.TraceID, cc.TraceID)
		require.Empty(t, cc.ParentSpanID)
		require.Equal(t, child.TaskID, cc.TaskID)
		next, r = reclaimAfterSuspension(t, s, next.ID, r.ID, "two", "three")
		resumed := signals.CorrelationFrom(WithTaskContext(ctx, TaskContext{Task: next, Run: r, Store: s}))
		require.Equal(t, c.RunID, resumed.RunID)
		require.NotEmpty(t, resumed.TraceID)
		require.NotEqual(t, cc.TraceID, resumed.TraceID)
		require.Empty(t, resumed.ParentSpanID)
		require.Equal(t, r.Attempt, resumed.Attempt)
	})
}
