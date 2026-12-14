package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/observability"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

type llmCaptureBoundaryProvider struct{}

func (p *llmCaptureBoundaryProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	return llm.Message{Role: "assistant", Content: "ok"}, nil
}

func (p *llmCaptureBoundaryProvider) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string, h llm.StreamHandler) error {
	if h != nil {
		h.OnDelta("ok")
	}
	return nil
}

func TestAttachLLMRequestCaptureStoresProviderBoundaryMessages(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-1", "Session"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	requestStore := databases.NewMemoryLLMRequestStore(chatStore)
	eng := &agent.Engine{
		LLM:       &llmCaptureBoundaryProvider{},
		Model:     "gpt-test",
		AgentRole: "fable",
	}

	attachLLMRequestCapture(eng, llmRequestCaptureConfig{
		Store:               requestStore,
		SessionID:           "sess-1",
		RunID:               "run-1",
		MessageID:           "assistant-1",
		ParentUserMessageID: "user-1",
		SpecialistID:        "fable",
	})

	messages := []llm.Message{
		{Role: "system", Content: "final system context"},
		{Role: "user", Content: "final user prompt after memory injection"},
	}
	tools := []llm.ToolSchema{{
		Name:        "read_file",
		Description: "Read a file",
		Parameters:  map[string]any{"type": "object"},
	}}
	if _, err := eng.LLM.Chat(ctx, messages, tools, "gpt-test"); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	requests, err := requestStore.ListLLMRequestsForMessage(ctx, nil, "sess-1", "assistant-1")
	if err != nil {
		t.Fatalf("ListLLMRequestsForMessage: %v", err)
	}
	if len(requests) != 1 {
		t.Fatalf("expected one captured request, got %d", len(requests))
	}
	if requests[0].MessageID != "assistant-1" || requests[0].ParentUserMessageID != "user-1" {
		t.Fatalf("expected message associations, got message=%q parent=%q", requests[0].MessageID, requests[0].ParentUserMessageID)
	}
	if requests[0].SpecialistID != "fable" || requests[0].Model != "gpt-test" {
		t.Fatalf("expected metadata from capture config/provider call, got specialist=%q model=%q", requests[0].SpecialistID, requests[0].Model)
	}

	var payload struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(requests[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if len(payload.Messages) != 2 {
		t.Fatalf("expected exact sent message array, got %#v", payload.Messages)
	}
	if payload.Messages[0].Role != "system" || payload.Messages[0].Content != "final system context" {
		t.Fatalf("expected system message captured, got %#v", payload.Messages[0])
	}
	if payload.Messages[1].Role != "user" || payload.Messages[1].Content != "final user prompt after memory injection" {
		t.Fatalf("expected user message captured, got %#v", payload.Messages[1])
	}
	if len(payload.Tools) != 1 || payload.Tools[0].Name != "read_file" {
		t.Fatalf("expected tool schema captured, got %#v", payload.Tools)
	}
}

func TestAttachLLMRequestCaptureDoesNotDuplicateEngineSnapshot(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-1", "Session"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	requestStore := databases.NewMemoryLLMRequestStore(chatStore)
	eng := &agent.Engine{
		LLM:       &llmCaptureBoundaryProvider{},
		Model:     "gpt-test",
		AgentRole: "fable",
	}

	attachLLMRequestCapture(eng, llmRequestCaptureConfig{
		Store:               requestStore,
		SessionID:           "sess-1",
		RunID:               "run-1",
		MessageID:           "assistant-1",
		ParentUserMessageID: "user-1",
		SpecialistID:        "fable",
	})

	messages := []llm.Message{{Role: "user", Content: "same provider call"}}
	tools := []llm.ToolSchema{{Name: "read_file"}}
	eng.OnLLMRequest(agent.LLMRequestSnapshot{
		ID:        "engine-req-1",
		Messages:  messages,
		Tools:     tools,
		Model:     "gpt-test",
		CreatedAt: time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC),
	})
	if _, err := eng.LLM.Chat(ctx, messages, tools, "gpt-test"); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	requests, err := requestStore.ListLLMRequestsForMessage(ctx, nil, "sess-1", "assistant-1")
	if err != nil {
		t.Fatalf("ListLLMRequestsForMessage: %v", err)
	}
	if len(requests) != 1 {
		t.Fatalf("expected one de-duplicated request, got %d", len(requests))
	}
	if requests[0].ID != "engine-req-1" {
		t.Fatalf("expected engine request ID to remain inspectable, got %q", requests[0].ID)
	}
}

func TestAttachLLMRequestCaptureReplacesPreviousTurnCapture(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-1", "Session"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	requestStore := databases.NewMemoryLLMRequestStore(chatStore)
	eng := &agent.Engine{
		LLM:       &llmCaptureBoundaryProvider{},
		Model:     "gpt-test",
		AgentRole: "fable",
	}

	attachLLMRequestCapture(eng, llmRequestCaptureConfig{
		Store:               requestStore,
		SessionID:           "sess-1",
		RunID:               "run-1",
		MessageID:           "assistant-1",
		ParentUserMessageID: "user-1",
		SpecialistID:        "fable",
	})
	if _, err := eng.LLM.Chat(ctx, []llm.Message{{Role: "user", Content: "turn one"}}, nil, "gpt-test"); err != nil {
		t.Fatalf("Chat turn one: %v", err)
	}

	attachLLMRequestCapture(eng, llmRequestCaptureConfig{
		Store:               requestStore,
		SessionID:           "sess-1",
		RunID:               "run-2",
		MessageID:           "assistant-2",
		ParentUserMessageID: "user-2",
		SpecialistID:        "fable",
	})
	if _, err := eng.LLM.Chat(ctx, []llm.Message{{Role: "user", Content: "turn two"}}, nil, "gpt-test"); err != nil {
		t.Fatalf("Chat turn two: %v", err)
	}

	firstTurn, err := requestStore.ListLLMRequestsForMessage(ctx, nil, "sess-1", "assistant-1")
	if err != nil {
		t.Fatalf("ListLLMRequestsForMessage assistant-1: %v", err)
	}
	secondTurn, err := requestStore.ListLLMRequestsForMessage(ctx, nil, "sess-1", "assistant-2")
	if err != nil {
		t.Fatalf("ListLLMRequestsForMessage assistant-2: %v", err)
	}
	if len(firstTurn) != 1 || len(secondTurn) != 1 {
		t.Fatalf("expected one request per turn, got first=%d second=%d", len(firstTurn), len(secondTurn))
	}

	var firstPayload, secondPayload struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(firstTurn[0].Payload, &firstPayload); err != nil {
		t.Fatalf("unmarshal first payload: %v", err)
	}
	if err := json.Unmarshal(secondTurn[0].Payload, &secondPayload); err != nil {
		t.Fatalf("unmarshal second payload: %v", err)
	}
	if len(firstPayload.Messages) != 1 || firstPayload.Messages[0].Content != "turn one" {
		t.Fatalf("expected first turn context to remain isolated, got %#v", firstPayload.Messages)
	}
	if len(secondPayload.Messages) != 1 || secondPayload.Messages[0].Content != "turn two" {
		t.Fatalf("expected second turn context, got %#v", secondPayload.Messages)
	}
}

// TestConfigureDurableChatEngineAttachesLLMRequestCapture guards the durable chat
// execution path (the path the chat UI actually uses) so provider-boundary context
// is captured and surfaced by the Context inspector. Regression for capture being
// wired only into the non-durable executeStreamChat/executeInternalJSONChat paths.
func TestConfigureDurableChatEngineAttachesLLMRequestCapture(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	chatStore := newPromptHandlerChatStore()
	if _, err := chatStore.EnsureSession(ctx, nil, "sess-1", "Session"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	requestStore := databases.NewMemoryLLMRequestStore(chatStore)

	eng := &agent.Engine{
		LLM:       &llmCaptureBoundaryProvider{},
		Model:     "gpt-test",
		AgentRole: "fable",
	}
	a := &app{llmRequestStore: requestStore}
	prepared := durableChatPreparedRun{
		exec: chatExecutionRequest{
			Engine: eng,
			RunRequest: chatRunRequest{
				SessionID:          "sess-1",
				UserMessageID:      "user-1",
				AssistantMessageID: "assistant-1",
			},
		},
	}

	a.configureDurableChatEngine(durable.Task{ID: "run-1"}, prepared, nil, nil)

	if _, err := eng.LLM.Chat(ctx, []llm.Message{
		{Role: "system", Content: "final system context after all manifold systems ran"},
		{Role: "user", Content: "final user prompt"},
	}, nil, "gpt-test"); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	requests, err := requestStore.ListLLMRequestsForMessage(ctx, nil, "sess-1", "assistant-1")
	if err != nil {
		t.Fatalf("ListLLMRequestsForMessage: %v", err)
	}
	if len(requests) != 1 {
		t.Fatalf("expected durable chat path to capture one LLM request, got %d", len(requests))
	}
	if requests[0].MessageID != "assistant-1" || requests[0].ParentUserMessageID != "user-1" {
		t.Fatalf("unexpected associations message=%q parent=%q", requests[0].MessageID, requests[0].ParentUserMessageID)
	}
}

func TestRequestCaptureSkipsPrivateObservationsAtBothBoundaries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	chat := newPromptHandlerChatStore()
	_, err := chat.EnsureSession(ctx, nil, "private", "fixture")
	require.NoError(t, err)
	store := databases.NewMemoryLLMRequestStore(chat)
	eng := &agent.Engine{LLM: &llmCaptureBoundaryProvider{}}
	attachLLMRequestCapture(eng, llmRequestCaptureConfig{Store: store, SessionID: "private", RunID: "run", MessageID: "assistant"})
	messages := []llm.Message{{Role: "tool", Content: "marker-page", BrowserEvidence: true}}
	resp, err := eng.LLM.Chat(ctx, messages, nil, "model")
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Content)
	messages[0].Content = "marker-stream"
	require.NoError(t, eng.LLM.ChatStream(ctx, messages, nil, "model", nil))
	messages[0].Content = "marker-snapshot"
	eng.OnLLMRequest(agent.LLMRequestSnapshot{Messages: messages, Model: "model"})
	records, err := store.ListLLMRequestsForMessage(ctx, nil, "private", "assistant")
	require.NoError(t, err)
	require.Len(t, records, 0)
	_, err = eng.LLM.Chat(ctx, []llm.Message{{Role: "user", Content: "ordinary"}}, nil, "model")
	require.NoError(t, err)
	records, err = store.ListLLMRequestsForMessage(ctx, nil, "private", "assistant")
	require.NoError(t, err)
	require.Len(t, records, 1)
	restrictChromeResearch(eng, chatRunRequest{ChromeOnly: true})
	_, err = eng.LLM.Chat(ctx, []llm.Message{{Role: "user", Content: "marker-question"}}, nil, "model")
	require.NoError(t, err)
	records, err = store.ListLLMRequestsForMessage(ctx, nil, "private", "assistant")
	require.NoError(t, err)
	require.Len(t, records, 1)
}

type checkingCaptureStore struct {
	persist.LLMRequestStore
	attempts   int
	bounded    bool
	firstError error
}

func (s *checkingCaptureStore) AppendLLMRequest(ctx context.Context, _ persist.LLMRequest) error {
	s.attempts++
	_, s.bounded = ctx.Deadline()
	if s.attempts == 1 {
		return s.firstError
	}
	return nil
}

func TestCaptureFailureDoesNotDiscloseOrBlockRetry(t *testing.T) {
	var logs bytes.Buffer
	original := log.Logger
	log.Logger = zerolog.New(&logs)
	defer func() { log.Logger = original }()
	store := &checkingCaptureStore{firstError: errors.New("marker-private-provider")}
	engine := &agent.Engine{LLM: &llmCaptureBoundaryProvider{}}
	attachLLMRequestCapture(engine, llmRequestCaptureConfig{Store: store, SessionID: "marker-session", MessageID: "m", RunID: "r"})
	for range 3 {
		out, err := engine.LLM.Chat(t.Context(), []llm.Message{{Role: "user", Content: "marker-prompt"}}, nil, "model")
		require.NoError(t, err)
		require.Equal(t, "ok", out.Content)
	}
	require.Equal(t, 2, store.attempts)
	require.NotContains(t, logs.String(), "marker-")
	require.Contains(t, logs.String(), "store_llm_request")
	require.Contains(t, string(observability.SanitizeLogLine(logs.Bytes())), "runtime.capture.failed")
	require.True(t, store.bounded)
}

func TestRequestCaptureSkipsMediaAndOversize(t *testing.T) {
	store := new(checkingCaptureStore)
	eng := &agent.Engine{LLM: &llmCaptureBoundaryProvider{}}
	attachLLMRequestCapture(eng, llmRequestCaptureConfig{Store: store, SessionID: "s", MessageID: "m", RunID: "r"})
	for _, msg := range []llm.Message{
		{Role: "user", Content: "private", Images: []llm.GeneratedImage{{Data: []byte("image-marker")}}},
		{Role: "user", Videos: []llm.GeneratedVideo{{Data: []byte("video-marker")}}},
		{Role: "user", Content: "data:image/png;base64,c2VjcmV0"},
		{Role: "user", Content: strings.Repeat("z", 5<<20)},
	} {
		_, err := eng.LLM.Chat(t.Context(), []llm.Message{msg}, nil, "model")
		require.NoError(t, err)
		eng.OnLLMRequest(agent.LLMRequestSnapshot{Messages: []llm.Message{msg}})
	}
	require.Zero(t, store.attempts)
}

func TestRequestPayloadRedactsTypedAndMalformedContent(t *testing.T) {
	tool := llm.ToolSchema{Name: "fixture", Parameters: map[string]any{"nested": []map[string]string{{"api-key": "marker-key"}}}}
	payload, err := buildLLMRequestPayload(agent.LLMRequestSnapshot{InputTokens: 23, Tools: []llm.ToolSchema{tool}, Messages: []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "one", Name: "fixture", Args: json.RawMessage(`{"incomplete":"marker-malformed`)}}},
		{Role: "tool", Content: "marker-command-output"},
		{Role: "user", Content: `{"password":"marker-password"}`},
	}})
	require.NoError(t, err)
	require.NotContains(t, string(payload), "marker-")
	require.Contains(t, string(payload), `"input_tokens":23`)
	require.Contains(t, string(payload), "fixture")
	require.Equal(t, "marker-key", tool.Parameters["nested"].([]map[string]string)[0]["api-key"])
}
