package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

type rejectedCompletion struct{ durable.Store }

func (rejectedCompletion) CompleteTask(context.Context, string, string, json.RawMessage) error {
	return errors.New("stale claim")
}

func TestDurableSignalsFollowCommittedState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		runError error
		want     signals.Outcome
	}{
		{"success", nil, signals.OutcomeSuccess}, {"failure", errors.New("private"), signals.OutcomeFailed}, {"suspend", durable.ErrSuspended, ""}, {"stale", nil, ""}, {"cancel", nil, signals.OutcomeCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := signalstest.New(t, nil)
			var store durable.Store = durable.NewMemoryStore()
			if tc.name == "stale" {
				store = rejectedCompletion{store}
			}
			a := &app{durableStore: store, recorder: rec}
			registry := durable.NewRegistry()
			registry.Register(durableChatQueue, durableChatRunTaskName, func(ctx context.Context, params map[string]any) (map[string]any, error) {
				return map[string]any{"result": "private reply"}, tc.runError
			})
			client := durable.NewClient(store)
			worker := durable.NewWorker(store, client, registry, durable.WorkerOptions{OnTransition: a.observeDurableChat})
			task, _, err := store.SpawnTask(t.Context(), durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName, RetryPolicy: durable.RetryPolicy{MaxAttempts: 1}})
			require.NoError(t, err)
			a.acceptedChat(t.Context(), task.ID)
			if tc.name == "cancel" {
				require.NoError(t, worker.CancelTask(t.Context(), 0, task.ID))
				require.NoError(t, worker.CancelTask(t.Context(), 0, task.ID))
			} else {
				err = worker.RunOnce(t.Context())
				if tc.name == "stale" {
					require.ErrorContains(t, err, "stale claim")
				} else {
					require.NoError(t, err)
				}
			}
			ends := signalstest.Of[signals.RunEnded](rec)
			require.Len(t, signalstest.Of[signals.RunStarted](rec), 1)
			if tc.want == "" {
				require.Empty(t, ends)
			} else {
				require.Len(t, ends, 1)
				require.Equal(t, tc.want, ends[0].Outcome)
			}
			for _, entry := range rec.Entries() {
				require.Equal(t, task.ID, entry.Correlation.RunID)
			}
		})
	}
}
