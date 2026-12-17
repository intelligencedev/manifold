package agentd

import (
	"encoding/json"
	"errors"
	chatpkg "manifold/internal/agentd/chat"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/config"
	"manifold/internal/durable"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/specialists"
	"manifold/internal/tools"
)

func emitFixtureTurn(out chatpkg.StreamWriter) {
	summary := &memory.SummaryResult{Triggered: true, EstimatedTokens: 3400, EstimatedTokensAfter: 87, TokenBudget: 3072, ContextWindowTokens: 4096, ReserveBufferTokens: 512, MessageCount: 10, SummarizedCount: 8}
	writeInitialSummaryEvent(out, nil)
	writeInitialSummaryEvent(out, summary)
	summary.Committed = true
	writeInitialSummaryEvent(out, summary)
	eng := &agent.Engine{}
	configureCommonStreamCallbacks(eng, out, false, false)
	eng.OnContextMetrics(agent.ContextMetrics{Phase: "provider", InputTokens: 87, ContextWindow: 4096, SummaryThreshold: 3072, ReserveTokens: 512, MessageCount: 2, RequestTokens: &agent.RequestTokenEstimates{Images: 12, Schemas: 17, Arguments: 4, FreshResults: 8, ReplayedResults: 6, CompactionSavings: 9}})
	eng.OnDelta("東京 ")
	eng.OnDelta("👍?")
	eng.OnStreamRollback("👍?")
	eng.OnDelta("✓")
	out.Write(buildChatStreamFinalPayload("東京 ✓", 41))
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
			newDurableChatEventWriter(attempt, task.ID, "session").Write(buildChatStreamFinalPayload("東京 ✓", 41))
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

func TestDurableRetryKeepsOneTranscript(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "retry.db"), WAL: true})
	require.NoError(t, err)
	defer db.Close()
	store := durable.NewSQLiteStore(db)
	require.NoError(t, store.Init(ctx))
	provider := &agentRunScriptedProvider{streamResponses: []agentRunStreamResponse{
		{Err: errors.New("provider unavailable")},
		{Deltas: []string{"recovered"}},
	}}
	reg := tools.NewRegistry()
	chat := newPromptHandlerChatStore()
	a := newHarnessAgentRunTestApp(provider, reg, chat)
	a.cfg.Workdir = t.TempDir()
	a.cfg.Harness = config.HarnessConfig{}
	a.engine.HarnessEnabled = false
	a.setToolViews(nil, reg)
	a.specRegistry = specialists.NewRegistry(config.LLMClientConfig{}, nil, nil, reg)
	a.durableStore = store
	a.durableClient = durable.NewClient(store)
	a.durableRegistry = durable.NewRegistry()
	a.registerDurableHandlers()
	worker := durable.NewWorker(store, a.durableClient, a.durableRegistry, durable.WorkerOptions{WorkerID: "retry"})
	req := httptest.NewRequestWithContext(ctx, "POST", "/api/chat/runs", strings.NewReader(`{"prompt":"retry me","session_id":"retry","memory_enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.chatRunsHandler().ServeHTTP(w, req)
	require.Equal(t, 201, w.Code)
	var start struct {
		Run       string `json:"run_id"`
		Session   string `json:"session_id"`
		User      string `json:"user_message_id"`
		Assistant string `json:"assistant_message_id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &start))
	require.NotEmpty(t, start.Run)
	require.NotEmpty(t, start.Session)
	require.NotEmpty(t, start.User)
	require.NotEmpty(t, start.Assistant)
	require.NoError(t, worker.RunOnce(ctx))
	first, found, err := store.GetTask(ctx, systemUserID, start.Run)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, durable.TaskStatusFailed, first.Status)
	_, retry, err := a.resumeOrAttachDurableChatRun(ctx, systemUserID, start.Run)
	require.NoError(t, err)
	require.True(t, retry)
	require.NoError(t, worker.RunOnce(ctx))
	end, retry, err := a.resumeOrAttachDurableChatRun(ctx, systemUserID, start.Run)
	require.NoError(t, err)
	require.False(t, retry)
	require.Equal(t, durable.TaskStatusCompleted, end.Status)
	require.Empty(t, provider.streamResponses)
	require.Len(t, chat.messages, 1)
	records := chat.messages[start.Session]
	require.Len(t, records, 2)
	require.Equal(t, "retry me", records[0].Content)
	require.Equal(t, "user", records[0].Role)
	require.Equal(t, start.User, records[0].ID)
	require.Equal(t, "recovered", records[1].Content)
	require.Equal(t, "assistant", records[1].Role)
	require.Equal(t, start.Assistant, records[1].ID)
}
