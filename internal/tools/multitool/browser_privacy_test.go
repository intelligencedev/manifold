package multitool

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"manifold/internal/durable"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
)

func TestBrowserPrivateDurableChild(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		ctx := t.Context()
		store := durable.NewMemoryStore()
		client := durable.NewClient(store)
		registry := durable.NewRegistry()
		var calls atomic.Int32
		var live, replay []byte
		registry.Register(durable.DefaultQueue, "fixture", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			reg := tools.NewRegistry()
			reg.Register(fakeTool{name: "browser", call: func(context.Context, json.RawMessage) (any, error) {
				calls.Add(1)
				if fail {
					return nil, errors.New("marker-error")
				}
				return map[string]string{"browser_result": "marker-receipt"}, nil
			}})
			pt := NewParallel(reg)
			reg.Register(pt)
			args := json.RawMessage(`{"tool_uses":[{"recipient_name":"functions.browser","tool_call_id":"child"}]}`)
			var err error
			live, err = reg.Dispatch(ctx, pt.Name(), args)
			if err != nil {
				return nil, err
			}
			replay, err = reg.Dispatch(ctx, pt.Name(), args)
			return map[string]any{}, err
		})
		worker := durable.NewWorker(store, client, registry, durable.WorkerOptions{WorkerID: "browser"})
		task, err := client.Spawn(ctx, durable.SpawnRequest{Queue: durable.DefaultQueue, Name: "fixture", Params: map[string]any{}})
		require.NoError(t, err)
		require.NoError(t, worker.RunOnce(ctx))
		raw, ok, err := store.GetCheckpoint(ctx, task.TaskID, "multi_tool_use_parallel:child")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, int32(1), calls.Load())
		if !fail {
			require.Contains(t, string(live), "marker-receipt")
		}
		require.NotContains(t, string(raw), "marker")
		require.NotContains(t, string(replay), "marker")
		require.Contains(t, string(replay), "stale_browser_binding")
	}
}
