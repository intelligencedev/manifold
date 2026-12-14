package durable

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPriorInputTiming(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		task, run := spawnClaimed(t, store, SpawnRequest{UserID: contractUser, Queue: "chat", Name: "root"})
		ctx := t.Context()
		for _, id := range []string{"one", "two"} {
			park(t, store, task, run, Wait{ID: id, Kind: WaitKindEvent, EventName: "input_answer." + id, Status: "waiting"})
			_, err := store.EmitEvent(ctx, task.UserID, task.Queue, "input_answer."+id, map[string]any{"text": "private"})
			require.NoError(t, err)
			store = reopen()
			task, run = claimQueue(t, store, "chat", "next")
			reader := store.(interface {
				PriorInputTiming(context.Context, Task, Run, string) (PriorTiming, bool)
			})
			p, ok := reader.PriorInputTiming(ctx, task, run, "input_answer.")
			require.True(t, ok)
			require.Equal(t, run.StartedAt.Sub(task.CreatedAt), p.Active+p.Queued+p.Input)
			other := task
			other.UserID++
			_, ok = reader.PriorInputTiming(ctx, other, run, "input_answer.")
			require.False(t, ok)
			_, ok = reader.PriorInputTiming(ctx, task, run, "inputXanswer.")
			require.False(t, ok)
			stop, cancel := context.WithCancel(ctx)
			cancel()
			_, ok = reader.PriorInputTiming(stop, task, run, "input_answer.")
			require.False(t, ok)
		}
	})
}

func TestMeasurePriorRejectsGaps(t *testing.T) {
	t.Parallel()
	at := func(sec int) time.Time { return time.Unix(int64(sec), 0) }
	task := Task{ID: "root", Attempt: 3, CreatedAt: at(0)}
	run := Run{TaskID: "root", Attempt: 3, StartedAt: at(17)}
	first := suspension{1, at(1), at(3), at(7)}
	for _, tc := range []struct {
		name string
		part suspension
		want bool
	}{
		{"racing answer", suspension{2, at(9), at(14), at(12)}, true},
		{"missing", suspension{}, false},
		{"duplicate", suspension{1, at(9), at(14), at(15)}, false},
		{"overlap", suspension{2, at(5), at(14), at(15)}, false},
		{"clock regression", suspension{2, at(9), at(8), at(15)}, false},
		{"future", suspension{2, at(9), at(14), at(18)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := measurePrior(task, run, []suspension{first, tc.part})
			require.Equal(t, tc.want, ok)
			if ok {
				require.Equal(t, PriorTiming{Queued: 6 * time.Second, Active: 7 * time.Second, Input: 4 * time.Second}, p)
			} else {
				require.Zero(t, p)
			}
		})
	}
}
