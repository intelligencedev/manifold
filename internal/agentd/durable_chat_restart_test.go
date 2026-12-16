package agentd

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/durable"
)

// chatAttempt claims the chat run as the next attempt and returns a writer for
// it, as the runtime does when an attempt starts.
func chatAttempt(t *testing.T, store durable.Store, task durable.Task, worker string) *durableChatEventWriter {
	t.Helper()
	ctx := context.Background()
	_, err := store.ReleaseRunsNotHeldBy(ctx, worker)
	require.NoError(t, err)
	claimed, run, ok, err := store.ClaimNext(ctx, []string{task.Queue}, worker, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	taskCtx := durable.WithTaskContext(ctx, durable.TaskContext{Task: claimed, Run: run, Store: store, Client: durable.NewClient(store)})
	return newDurableChatEventWriter(taskCtx, task.ID, "session-1")
}

func chatEventTypes(t *testing.T, store durable.Store, taskID string) ([]string, []map[string]any) {
	t.Helper()
	events, _, found, err := store.ListTaskEvents(context.Background(), systemUserID, taskID, 0)
	require.NoError(t, err)
	require.True(t, found)
	var types []string
	var rollbacks []map[string]any
	for _, event := range events {
		payload, ok := durableChatEventPayload(event)
		if !ok {
			continue
		}
		typ := durableChatPayloadString(payload, "type")
		types = append(types, typ)
		if typ == "delta_rollback" {
			rollbacks = append(rollbacks, payload)
		}
	}
	return types, rollbacks
}

func TestDurableChatEventWriterRollsBackUnfinishedText(t *testing.T) {
	t.Parallel()
	delta := func(data string) map[string]any { return map[string]any{"type": "delta", "data": data} }
	assistantAdded := map[string]any{"type": "context_metrics", "phase": agent.ContextMetricPhaseAssistantAdded}
	preModel := map[string]any{"type": "context_metrics", "phase": "pre_model"}
	cases := []struct {
		name  string
		first []map[string]any
		// want is the rollback count the next attempt records; 0 means none.
		want int
	}{{
		name: "text step stopped mid-reply",
		// " wörld 🌊" is 9 UTF-16 units: the emoji takes two, spaces count.
		first: []map[string]any{{"type": "run_started"}, preModel, {"type": "thought_summary", "data": "planning"}, delta(" Hello"), delta(" wörld 🌊")},
		want:  6 + 9,
	}, {
		name:  "step finished before an approval",
		first: []map[string]any{delta("I will run it."), assistantAdded, {"type": "tool_start", "tool_id": "t1"}, {"type": "input_request", "request_id": "r1", "question": "Approve?"}},
	}, {
		name:  "second step stopped after a tool result",
		first: []map[string]any{delta("Checking. "), assistantAdded, {"type": "tool_start", "tool_id": "t1"}, {"type": "tool_result", "tool_id": "t1"}, preModel, delta("The file"), delta(" is")},
		want:  len("The file is"),
	}, {
		name:  "no reply text yet",
		first: []map[string]any{{"type": "run_started"}, {"type": "thought_summary", "data": "planning"}},
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := durable.NewMemoryStore()
			_, task := spawnDurableChatTestRun(t, store)
			first := chatAttempt(t, store, task, "old")
			for _, payload := range tc.first {
				first.Write(payload)
			}

			second := chatAttempt(t, store, task, "new")
			second.Write(delta("Fresh"))

			types, rollbacks := chatEventTypes(t, store, task.ID)
			if tc.want == 0 {
				require.Empty(t, rollbacks)
				return
			}
			require.Len(t, rollbacks, 1)
			require.EqualValues(t, tc.want, rollbacks[0]["count"])
			require.EqualValues(t, 2, rollbacks[0]["attempt"])
			// The rollback lands after the old text and before the new.
			require.Equal(t, []string{"delta_rollback", "delta"}, types[len(types)-2:])
		})
	}
}

func TestDurableChatEventWriterRollsBackOncePerInterruption(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	_, task := spawnDurableChatTestRun(t, store)
	for attempt := 1; attempt <= 3; attempt++ {
		writer := chatAttempt(t, store, task, fmt.Sprintf("worker-%d", attempt))
		// Rebuilding the writer within the same attempt finds nothing new to
		// take back.
		taskCtx, ok := durable.FromContext(writer.ctx)
		require.True(t, ok)
		newDurableChatEventWriter(durable.WithTaskContext(context.Background(), taskCtx), task.ID, "session-1")
		writer.Write(map[string]any{"type": "delta", "data": "Same opening"})
	}
	_, rollbacks := chatEventTypes(t, store, task.ID)
	require.Len(t, rollbacks, 2, "attempts two and three each take back one interrupted opening")
	for i, rollback := range rollbacks {
		require.EqualValues(t, len("Same opening"), rollback["count"])
		require.EqualValues(t, i+2, rollback["attempt"])
	}
}
