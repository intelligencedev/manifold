package chat

import (
	"context"
	"errors"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	"manifold/internal/workspaces"

	"github.com/stretchr/testify/require"
)

type durableFinalProvider struct{}

func (durableFinalProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	return llm.Message{Role: "assistant", Content: "done"}, nil
}

func (durableFinalProvider) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string, handler llm.StreamHandler) error {
	handler.OnDelta("done")
	return nil
}

func TestDurableHelpers(t *testing.T) {
	params, err := DurableRequestParams(struct {
		Prompt string `json:"prompt"`
	}{Prompt: "hello"})
	if err != nil || params["prompt"] != "hello" {
		t.Fatalf("DurableRequestParams()=%v, err=%v", params, err)
	}
	var decoded struct {
		Prompt string `json:"prompt"`
	}
	if err := DecodeDurableParams(params, &decoded); err != nil || decoded.Prompt != "hello" {
		t.Fatalf("DecodeDurableParams()=%+v, err=%v", decoded, err)
	}
	if got := DurableIdempotencyKey("session", "prompt", "assistant", "user"); got != "chat:session:assistant" {
		t.Fatalf("DurableIdempotencyKey()=%q", got)
	}
	result := DurableResultPayload("run", "session", "user", "assistant", "done", 12)
	if result["run_id"] != "run" || result["durationMs"] != int64(12) {
		t.Fatalf("DurableResultPayload()=%#v", result)
	}
	ctx := WithCheckedOutWorkspaceContext(context.Background(), "project", &workspaces.Workspace{BaseDir: "/tmp/project"})
	if baseDir, ok := sandbox.BaseDirFromContext(ctx); !ok || baseDir != "/tmp/project" {
		t.Fatalf("workspace base dir=%q, ok=%v", baseDir, ok)
	}
}

func TestRunDurableTaskClosesLifecycleOnUnavailableEngine(t *testing.T) {
	var started, flushed bool
	_, err := RunDurableTask(context.Background(), nil, func(context.Context, map[string]any) (DurableExecution, error) {
		return DurableExecution{
			Start:       func() { started = true },
			Flush:       func() { flushed = true },
			HandleError: func(err error) (map[string]any, error) { return nil, err },
		}, nil
	})
	if err == nil || !started || !flushed {
		t.Fatalf("err=%v started=%v flushed=%v", err, started, flushed)
	}
}

func TestRunDurableTaskPropagatesCompletionFailure(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("save completed turn")
	_, err := RunDurableTask(context.Background(), nil, func(context.Context, map[string]any) (DurableExecution, error) {
		return DurableExecution{
			Engine: &agent.Engine{
				LLM:      durableFinalProvider{},
				Tools:    tools.NewRegistry(),
				MaxSteps: 1,
			},
			Complete: func(string, int64) (map[string]any, error) {
				return nil, wantErr
			},
		}, nil
	})

	if !errors.Is(err, wantErr) {
		t.Fatalf("RunDurableTask() error = %v, want %v", err, wantErr)
	}
}

func TestDurableRunAdmission(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	deps := DurableSpawnDeps{Store: store, Client: durable.NewClient(store), Registry: durable.NewRegistry(), Queue: "chat", TaskName: "root"}
	req := RunRequest{SessionID: "  desktop  ", UserMessageID: " in ", AssistantMessageID: " out ", ProjectID: " project ", Prompt: " keep spaces ", ChromeOnly: true}
	req.Normalize()
	require.Equal(t, NormalizeSessionID("desktop"), req.SessionID)
	require.Equal(t, "in", req.UserMessageID)
	require.Equal(t, "out", req.AssistantMessageID)
	require.Equal(t, "project", req.ProjectID)
	require.Equal(t, " keep spaces ", req.Prompt)
	request := DurableSpawnRequest{Request: req, Endpoint: " /chat ", Owner: 4, UserID: new(int64(4))}
	var events []string
	deps.PersistUserMessage = func(_ context.Context, id *int64, got RunRequest) error {
		require.Equal(t, request.UserID, id)
		require.Equal(t, req, got)
		events = append(events, "persist")
		return nil
	}
	deps.Accepted = func(id string) { events = append(events, "accepted:"+id) }
	deps.RecordRun = func(task durable.Task, got RunRequest) { events = append(events, "record:"+task.ID) }
	_, err := SpawnDurableRun(t.Context(), deps, request)
	require.ErrorIs(t, err, durable.ErrNotFound)
	require.Empty(t, events)
	deps.Registry.Register("chat", "root", func(context.Context, map[string]any) (map[string]any, error) {
		t.Fatal("admission executed the worker")
		return nil, nil
	})
	task, err := SpawnDurableRun(t.Context(), deps, request)
	require.NoError(t, err)
	require.NotEmpty(t, task.ID)
	require.Equal(t, int64(4), task.UserID)
	require.Equal(t, 1, task.RetryPolicy.MaxAttempts)
	var params struct {
		Request  RunRequest
		Endpoint string
	}
	require.NoError(t, DecodeDurableParams(task.Params, &params))
	require.Equal(t, req, params.Request)
	require.Equal(t, "/chat", params.Endpoint)
	again, err := SpawnDurableRun(t.Context(), deps, request)
	require.NoError(t, err)
	require.Equal(t, task.ID, again.ID)
	require.Equal(t, []string{"persist", "accepted:" + task.ID, "record:" + task.ID, "persist", "record:" + task.ID}, events)
	events = nil
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = SpawnDurableRun(canceled, deps, request)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, events)
	request.Request.AssistantMessageID = "another"
	stopped, stop := context.WithCancel(t.Context())
	defer stop()
	deps.PersistUserMessage = func(context.Context, *int64, RunRequest) error { stop(); return nil }
	_, err = SpawnDurableRun(stopped, deps, request)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, events)
	deps.PersistUserMessage = func(context.Context, *int64, RunRequest) error { return context.DeadlineExceeded }
	_, err = SpawnDurableRun(t.Context(), deps, request)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Empty(t, events)
}
