package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
	"manifold/internal/observability"
	"manifold/internal/persistence/sqlite"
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

func TestReconcileDurableChatAfterInterruptedRecording(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(home, "tasks.db"), WAL: true})
	require.NoError(t, err)
	defer db.Close()
	store := durable.NewSQLiteStore(db)
	first := observability.NewDesktopRecorder(home)
	a := &app{durableStore: store, recorder: first}
	spawn := func(owner int64, name string) durable.Task {
		task, _, err := store.SpawnTask(ctx, durable.SpawnRequest{Queue: durableChatQueue, Name: name, UserID: owner, Params: map[string]any{"prompt": "private-input"}})
		require.NoError(t, err)
		return task
	}
	done := spawn(systemUserID, durableChatRunTaskName)
	a.acceptedChat(ctx, done.ID)
	claimed, run, ok, err := store.ClaimNext(ctx, []string{durableChatQueue}, "fixture", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, done.ID, claimed.ID)
	require.NoError(t, store.CompleteTask(ctx, done.ID, run.ID, json.RawMessage(`{"answer":"private-result"}`)))
	for _, kind := range []string{"lost", "already counted", "not observed", "unrelated", "other owner", "active"} {
		name, owner := durableChatRunTaskName, systemUserID
		if kind == "unrelated" {
			name = "other-task"
		}
		if kind == "other owner" {
			owner = 77
		}
		task := spawn(owner, name)
		if kind != "not observed" {
			a.acceptedChat(ctx, task.ID)
		}
		if kind == "active" {
			continue
		}
		require.NoError(t, store.CancelTask(ctx, owner, task.ID))
		if kind == "already counted" {
			a.observeDurableChat(ctx, task, durable.TaskStatusCancelled)
		}
	}
	require.NoError(t, first.Shutdown(ctx))
	second := observability.NewDesktopRecorder(home)
	defer second.Shutdown(ctx)
	a.recorder = second
	for range 2 {
		require.NoError(t, a.reconcileDurableChat(ctx))
		s, err := second.Overview(ctx, "1h")
		require.NoError(t, err)
		require.EqualValues(t, 3, s.Runs.Ended)
		require.EqualValues(t, 2, s.Runs.Cancelled)
		require.EqualValues(t, 1, s.Runs.Success)
	}
	page, err := second.Events(ctx, observability.EventQuery{Window: "1h", Limit: 100})
	require.NoError(t, err)
	data, err := json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-")
	require.NotContains(t, string(data), done.ID)
	_, err = second.History(ctx, "clear", 0, false)
	require.NoError(t, err)
	require.NoError(t, a.reconcileDurableChat(ctx))
	s, err := second.Overview(ctx, "1h")
	require.NoError(t, err)
	require.Zero(t, s.Runs.Ended)
}

func TestCommittedDurableTiming(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		attempt int
		delay   time.Duration
		want    bool
	}{
		{"first", 1, time.Second, true}, {"resumed", 2, time.Second, false}, {"clock regression", 1, -time.Second, false}, {"future claim", 1, time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := signalstest.New(t, nil)
			a := app{recorder: rec}
			accepted := time.Now().UTC().Add(-2 * time.Second)
			task := durable.Task{ID: "task_fixture", Queue: durableChatQueue, Name: durableChatRunTaskName, Attempt: tc.attempt, CreatedAt: accepted}
			run := durable.Run{TaskID: task.ID, Attempt: task.Attempt, StartedAt: accepted.Add(tc.delay)}
			ctx := durable.WithTaskContext(t.Context(), durable.TaskContext{Task: task, Run: run})
			a.observeDurableChat(ctx, task, durable.TaskStatusCompleted)
			ended := signalstest.Of[signals.RunEnded](rec)
			require.Len(t, ended, 1)
			if tc.want {
				require.Equal(t, time.Second, ended[0].QueueWait)
				require.Equal(t, ended[0].Wall, ended[0].Active+ended[0].QueueWait)
			} else {
				require.Zero(t, ended[0].QueueWait)
				require.Zero(t, ended[0].Active)
			}
		})
	}
}

func TestDurableChatResumesWithMeasuredInputTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		store := durable.NewMemoryStore()
		rec := signalstest.New(t, nil)
		a := &app{durableStore: store, recorder: rec}
		registry := durable.NewRegistry()
		name := durableChatInputAnswerEvent("private")
		registry.Register(durableChatQueue, durableChatRunTaskName, func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			_, err := durable.AwaitEvent[map[string]any](ctx, name, 0)
			return nil, err
		})
		worker := durable.NewWorker(store, durable.NewClient(store), registry, durable.WorkerOptions{PriorTiming: a.priorChatTiming, OnTransition: a.observeDurableChat})
		task, _, err := store.SpawnTask(ctx, durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName})
		require.NoError(t, err)
		a.acceptedChat(ctx, task.ID)
		require.NoError(t, worker.RunOnce(ctx))
		require.Empty(t, signalstest.Of[signals.RunEnded](rec))
		time.Sleep(12 * time.Second)
		_, err = store.EmitEvent(ctx, systemUserID, durableChatQueue, name, map[string]any{"answer": "private"})
		require.NoError(t, err)
		require.NoError(t, worker.RunOnce(ctx))
		ends := signalstest.Of[signals.RunEnded](rec)
		require.Len(t, ends, 1)
		end := ends[0]
		require.False(t, end.Resumed, "an input reply does not imply a new process")
		require.Equal(t, end.Wall, end.Active+end.HumanWait+end.QueueWait)
		require.Equal(t, 12*time.Second, end.HumanWait)
		foreign := task
		foreign.UserID = 71
		a.observeDurableChat(ctx, foreign, durable.TaskStatusCompleted)
		require.Len(t, signalstest.Of[signals.RunEnded](rec), 1)
	})
}

func TestChatStartedBeforeThisRuntime(t *testing.T) {
	t.Parallel()
	recorder := signalstest.New(t, nil)
	a := app{recorder: recorder, runtimeStarted: time.Now().UTC().Add(-time.Second)}
	task := durable.Task{ID: "task_fixture", Queue: durableChatQueue, Name: durableChatRunTaskName, Attempt: 1, CreatedAt: a.runtimeStarted.Add(-time.Hour)}
	run := durable.Run{TaskID: task.ID, Attempt: 1, StartedAt: a.runtimeStarted}
	ctx := durable.WithTaskContext(t.Context(), durable.TaskContext{Task: task, Run: run})
	a.observeDurableChat(ctx, task, durable.TaskStatusCompleted)
	ended := signalstest.Of[signals.RunEnded](recorder)
	require.Len(t, ended, 1)
	require.True(t, ended[0].Resumed)
	require.Zero(t, ended[0].QueueWait)
	require.Zero(t, ended[0].Active)
}
