package agentd

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/durable"
	"manifold/internal/persistence/sqlite"
)

func emitFixtureTurn(out chatEventWriter) {
	eng := &agent.Engine{}
	configureCommonStreamCallbacks(eng, out, false, false)
	eng.OnContextMetrics(agent.ContextMetrics{Phase: "provider", InputTokens: 87, ContextWindow: 4096, SummaryThreshold: 3072, ReserveTokens: 512, MessageCount: 2, RequestTokens: &agent.RequestTokenEstimates{Images: 12, Schemas: 17, Arguments: 4, FreshResults: 8, ReplayedResults: 6, CompactionSavings: 9}})
	eng.OnDelta("東京 ")
	eng.OnDelta("👍?")
	eng.OnStreamRollback("👍?")
	eng.OnDelta("✓")
	out.write(buildChatStreamFinalPayload("東京 ✓", 41))
}

func chatFrames(t *testing.T, body string) []map[string]any {
	t.Helper()
	var frames []map[string]any
	for line := range strings.SplitSeq(body, "\n") {
		if raw, ok := strings.CutPrefix(line, "data:"); ok {
			var frame map[string]any
			require.NoError(t, json.Unmarshal([]byte(raw), &frame))
			if frame["type"] != nil {
				frames = append(frames, frame)
			}
		}
	}
	return frames
}

// The same fixture drives the Vue byte-stream reader and rollback reducer.
func TestChatWireContract(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "agentd-ui", "tests", "fixtures", "chat-events.json"))
	require.NoError(t, err)
	var expected []map[string]any
	require.NoError(t, json.Unmarshal(raw, &expected))
	rec := httptest.NewRecorder()
	stream, err := newChatSSEWriter(rec)
	require.NoError(t, err)
	emitFixtureTurn(stream)
	require.Equal(t, expected, chatFrames(t, rec.Body.String()))
	for _, kind := range []string{"memory", "sqlite"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			var store durable.Store = durable.NewMemoryStore()
			if kind == "sqlite" {
				db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "wire.db"), WAL: true})
				require.NoError(t, err)
				defer db.Close()
				store = durable.NewSQLiteStore(db)
				require.NoError(t, store.Init(ctx))
			}
			a, task := spawnDurableChatTestRun(t, store)
			_, run, ok, err := store.ClaimNext(ctx, []string{task.Queue}, "worker", time.Minute)
			require.NoError(t, err)
			require.True(t, ok)
			attempt := durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Store: store, Client: a.durableClient})
			emitFixtureTurn(newDurableChatEventWriter(attempt, task.ID, "session"))
			// A resumed delivery must not append the same final again.
			newDurableChatEventWriter(attempt, task.ID, "session").write(buildChatStreamFinalPayload("東京 ✓", 41))
			require.NoError(t, store.CompleteTask(ctx, task.ID, run.ID, json.RawMessage(`{"result":"東京 ✓"}`)))
			events, _, _, err := store.ListTaskEvents(ctx, task.UserID, task.ID, 0)
			require.NoError(t, err)
			var want []map[string]any
			for _, event := range events {
				payload, ok := durableChatEventPayload(event)
				if !ok {
					continue
				}
				require.Less(t, len(want), len(expected))
				require.Equal(t, task.ID, payload["run_id"])
				require.Equal(t, "session", payload["session_id"])
				require.NotContains(t, payload, "sequence")
				delete(payload, "run_id")
				delete(payload, "session_id")
				require.Equal(t, expected[len(want)], payload)
				payload["run_id"] = task.ID
				payload["session_id"] = "session"
				payload["sequence"] = float64(event.Sequence)
				want = append(want, payload)
			}
			require.Len(t, want, len(expected))
			require.Equal(t, want, chatFrames(t, serveChatRunEventsForTest(t, a, task.ID, 0, time.Second)))
			after := int64(want[2]["sequence"].(float64))
			require.Equal(t, want[3:], chatFrames(t, serveChatRunEventsForTest(t, a, task.ID, after, time.Second)))
		})
	}
}
