package google

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

type streamRecorder struct {
	deltas    []string
	calls     []llm.ToolCall
	images    []llm.GeneratedImage
	summaries []string
}

func (s *streamRecorder) OnDelta(content string) { s.deltas = append(s.deltas, content) }
func (s *streamRecorder) OnToolCall(tc llm.ToolCall) {
	s.calls = append(s.calls, tc)
}
func (s *streamRecorder) OnImage(img llm.GeneratedImage) {
	s.images = append(s.images, img)
}
func (s *streamRecorder) OnVideo(llm.GeneratedVideo) {}
func (s *streamRecorder) OnThoughtSummary(summary string) {
	s.summaries = append(s.summaries, summary)
}
func (s *streamRecorder) OnThoughtSignature(string) {}

func TestChatSuccess(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		defer r.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usageMetadata":{"promptTokenCount":12,"cachedContentTokenCount":4,"candidatesTokenCount":6,"thoughtsTokenCount":2},"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	cfg := config.GoogleConfig{
		APIKey:  "k",
		Model:   "test-model",
		BaseURL: srv.URL,
	}
	client, err := New(cfg, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := signalstest.New(t, nil)
	msg, err := client.Chat(llm.WithAttemptRecorder(t.Context(), rec), []llm.Message{
		{Role: "system", Content: "do"},
		{Role: "user", Content: "hi"},
	}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if msg.Content != "hello" {
		t.Fatalf("expected hello, got %q", msg.Content)
	}
	ends := signalstest.Of[signals.AttemptEnded](rec)
	require.Len(t, ends, 1)
	require.Equal(t, signals.Usage{State: signals.UsageMeasured, Input: 12, Output: 8, Cached: 4, Reasoning: 2}, ends[0].Usage)
	if gotPath != "/v1beta/models/test-model:generateContent" {
		t.Fatalf("unexpected path %q", gotPath)
	}
}

func TestChatUsesConfiguredCachedContent(t *testing.T) {
	var gotCachedContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if v, ok := body["cachedContent"].(string); ok {
			gotCachedContent = v
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{
		APIKey:  "k",
		Model:   "test-model",
		BaseURL: srv.URL,
		ContextCache: config.GoogleContextCacheConfig{
			Enabled:       true,
			CachedContent: "cachedContents/cache-1",
		},
	}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	_, err = client.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if gotCachedContent != "cachedContents/cache-1" {
		t.Fatalf("expected cachedContent to be sent, got %q", gotCachedContent)
	}
}

func TestChatAutoCreatesContextCacheForSystemPrefix(t *testing.T) {
	var cacheCreateCalled bool
	var generateBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1beta/cachedContents":
			cacheCreateCalled = true
			if _, ok := body["systemInstruction"]; !ok {
				t.Fatalf("expected systemInstruction in cache create body: %#v", body)
			}
			_, _ = w.Write([]byte(`{"name":"cachedContents/auto-1"}`))
		case strings.Contains(r.URL.Path, ":generateContent"):
			generateBody = body
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{
		APIKey:  "k",
		Model:   "test-model",
		BaseURL: srv.URL,
		ContextCache: config.GoogleContextCacheConfig{
			Enabled:     true,
			AutoCreate:  true,
			TTLSeconds:  60,
			CacheSystem: true,
		},
	}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	_, err = client.Chat(context.Background(), []llm.Message{
		{Role: "system", Content: "do"},
		{Role: "user", Content: "hi"},
	}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !cacheCreateCalled {
		t.Fatalf("expected cache create request")
	}
	if got := generateBody["cachedContent"]; got != "cachedContents/auto-1" {
		t.Fatalf("expected generate request to reference cache, got %#v", got)
	}
	contents, _ := generateBody["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected system prefix removed from generate contents, got %#v", generateBody["contents"])
	}
}

func TestTokenizerCountMessages(t *testing.T) {
	t.Parallel()

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		defer r.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode countTokens request: %v", err)
		}
		if _, ok := body["contents"]; !ok {
			t.Fatalf("expected contents in request body: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"totalTokens":7}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "test-model", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	tok := client.Tokenizer(nil)
	count, err := tok.CountMessagesTokens(context.Background(), []llm.Message{{Role: "user", Content: "hello"}})
	if err != nil {
		t.Fatalf("CountMessagesTokens returned error: %v", err)
	}
	if count != 7 {
		t.Fatalf("expected 7 tokens, got %d", count)
	}
	if gotPath != "/v1beta/models/test-model:countTokens" {
		t.Fatalf("unexpected path %q", gotPath)
	}
}

func TestChatStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":streamGenerateContent") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}]}`,
			`{"candidates":[{"content":{"role":"model","parts":[{"text":" world"}]}}]}`,
		}
		for _, c := range chunks {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(srv.Close)

	cfg := config.GoogleConfig{
		APIKey:  "k",
		Model:   "test-model",
		BaseURL: srv.URL,
	}
	client, err := New(cfg, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := &streamRecorder{}
	err = client.ChatStream(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "", rec)
	if err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}
	got := strings.Join(rec.deltas, "")
	if got != "hello world" {
		t.Fatalf("unexpected deltas %q", got)
	}
}

func TestShouldIncludeThoughtSummaries(t *testing.T) {
	cases := map[string]bool{
		"":                      false,
		"gemini-1.5-pro":        false,
		"gemini-2.5-pro":        true,
		"gemini-3-pro-preview":  true,
		"models/gemini-2.5-pro": true,
		"projects/p/locations/l/models/gemini-3-pro":    true,
		"publishers/google/models/gemini-2.5-flash":     true,
		"publishers/google/models/gemini-1.5-pro":       false,
		"projects/p/locations/l/models/custom-model":    false,
		"projects/p/locations/l/models/gemini-2.5-test": true,
	}
	for model, want := range cases {
		if got := shouldIncludeThoughtSummaries(model); got != want {
			t.Fatalf("shouldIncludeThoughtSummaries(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestChatStreamThoughtSummary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":streamGenerateContent") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"Reasoning step","thought":true}]}}]}`,
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"Answer"}]}}]}`,
		}
		for _, c := range chunks {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(srv.Close)

	cfg := config.GoogleConfig{
		APIKey:  "k",
		Model:   "gemini-3-pro-preview",
		BaseURL: srv.URL,
	}
	client, err := New(cfg, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := &streamRecorder{}
	err = client.ChatStream(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "", rec)
	if err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}
	if len(rec.summaries) == 0 {
		t.Fatalf("expected thought summary events")
	}
	if rec.summaries[len(rec.summaries)-1] != "Reasoning step" {
		t.Fatalf("unexpected summary %q", rec.summaries[len(rec.summaries)-1])
	}
}

// TestChatStreamIncrementalThoughts verifies that multiple incremental thought
// chunks are accumulated correctly (rolling summaries as per Gemini docs).
func TestChatStreamIncrementalThoughts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":streamGenerateContent") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		// Simulate incremental thought summaries followed by answer
		chunks := []string{
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"Step 1: ","thought":true}]}}]}`,
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"analyze","thought":true}]}}]}`,
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"Final answer"}]}}]}`,
		}
		for _, c := range chunks {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(srv.Close)

	cfg := config.GoogleConfig{
		APIKey:  "k",
		Model:   "gemini-2.5-pro",
		BaseURL: srv.URL,
	}
	client, err := New(cfg, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := &streamRecorder{}
	err = client.ChatStream(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "", rec)
	if err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	// Should have received 2 thought summary events (one per thought chunk)
	if len(rec.summaries) != 2 {
		t.Fatalf("expected 2 thought summary events, got %d: %v", len(rec.summaries), rec.summaries)
	}
	// Each summary should be cumulative (rolling)
	if rec.summaries[0] != "Step 1: " {
		t.Fatalf("expected first summary 'Step 1: ', got %q", rec.summaries[0])
	}
	if rec.summaries[1] != "Step 1: analyze" {
		t.Fatalf("expected second summary 'Step 1: analyze', got %q", rec.summaries[1])
	}
	// Should have received the final answer
	if strings.Join(rec.deltas, "") != "Final answer" {
		t.Fatalf("expected delta 'Final answer', got %q", strings.Join(rec.deltas, ""))
	}
}

func TestChatFunctionCalling(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"doThing","id":"call-1","args":{"x":1}}}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	msg, err := client.Chat(context.Background(), []llm.Message{
		{Role: "user", Content: "hi"},
	}, []llm.ToolSchema{
		{Name: "doThing", Description: "test fn", Parameters: map[string]any{"type": "object"}},
	}, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "doThing" {
		t.Fatalf("expected tool call, got %+v", msg.ToolCalls)
	}
	if len(body) == 0 {
		t.Fatalf("expected request body to be captured")
	}
	cfg, ok := body["toolConfig"].(map[string]any)
	if !ok {
		t.Fatalf("expected toolConfig in request")
	}
	fcfg, ok := cfg["functionCallingConfig"].(map[string]any)
	if !ok || fcfg["mode"] != "AUTO" {
		t.Fatalf("expected functionCallingConfig with mode AUTO, got %#v", cfg)
	}
	// In AUTO mode, allowedFunctionNames should not be set per Google API requirements
	if names, ok := fcfg["allowedFunctionNames"]; ok && names != nil {
		t.Fatalf("expected allowedFunctionNames to be unset in AUTO mode, got %#v", names)
	}
}

func TestToolResponseIsForwarded(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	_, err = client.Chat(context.Background(), []llm.Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "lookup", ID: "c1", Args: json.RawMessage(`{"foo":"bar"}`), ThoughtSignature: "c2ln"}}},
		{Role: "tool", ToolID: "c1", Content: `{"result":"ok"}`},
	}, []llm.ToolSchema{{Name: "lookup", Parameters: map[string]any{"type": "object"}}}, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	contents, ok := body["contents"].([]any)
	if !ok || len(contents) < 3 {
		t.Fatalf("expected at least 3 contents, got %#v", body["contents"])
	}
	toolMsg, ok := contents[2].(map[string]any)
	if !ok {
		t.Fatalf("expected map for tool content, got %#v", contents[2])
	}
	parts, ok := toolMsg["parts"].([]any)
	if !ok || len(parts) == 0 {
		t.Fatalf("expected parts for tool content, got %#v", toolMsg["parts"])
	}
	fr, ok := parts[0].(map[string]any)["functionResponse"].(map[string]any)
	if !ok {
		t.Fatalf("expected functionResponse part, got %#v", parts[0])
	}
	if fr["name"] != "lookup" {
		t.Fatalf("expected functionResponse name lookup, got %v", fr["name"])
	}
	if fr["id"] != "c1" {
		t.Fatalf("expected functionResponse id c1, got %v", fr["id"])
	}
	// ensure thought signature round-tripped on assistant functionCall part
	assistant, ok := contents[1].(map[string]any)
	if !ok {
		t.Fatalf("expected assistant content map, got %#v", contents[1])
	}
	parts2, ok := assistant["parts"].([]any)
	if !ok || len(parts2) == 0 {
		t.Fatalf("expected parts slice in assistant content")
	}
	thoughtSig := parts2[0].(map[string]any)["thoughtSignature"]
	if thoughtSig == nil {
		t.Fatalf("expected thoughtSignature on functionCall part")
	}
	functionCall, ok := parts2[0].(map[string]any)["functionCall"].(map[string]any)
	if !ok {
		t.Fatalf("expected functionCall part, got %#v", parts2[0])
	}
	if functionCall["id"] != "c1" {
		t.Fatalf("expected functionCall id c1, got %#v", functionCall["id"])
	}
	// Tool responses should NOT echo thought signatures back; Google guidance is to
	// include thought signatures only on their original parts (typically model text
	// and/or functionCall parts). Attaching them to tool responses can cause API
	// instability.
}

func TestRejectedToolCallRetryShapeIsForwarded(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	_, err = client.Chat(context.Background(), []llm.Message{
		{Role: "user", Content: "go"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "agent_response", ID: "call_terminal", Args: json.RawMessage(`{"text":"too soon"}`)}}},
		{Role: "tool", ToolID: "call_terminal", Content: "Tool call rejected by harness before execution: complete required steps first."},
		{Role: "user", Content: "The terminal tool cannot be called yet. Complete the required step first."},
	}, []llm.ToolSchema{{Name: "agent_response", Parameters: map[string]any{"type": "object"}}}, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}

	contents, ok := body["contents"].([]any)
	if !ok || len(contents) != 4 {
		t.Fatalf("expected 4 contents, got %#v", body["contents"])
	}
	assistant, ok := contents[1].(map[string]any)
	if !ok || assistant["role"] != "model" {
		t.Fatalf("expected model tool call content, got %#v", contents[1])
	}
	assistantParts, ok := assistant["parts"].([]any)
	if !ok || len(assistantParts) != 1 {
		t.Fatalf("expected assistant parts, got %#v", assistant["parts"])
	}
	functionCall, ok := assistantParts[0].(map[string]any)["functionCall"].(map[string]any)
	if !ok || functionCall["id"] != "call_terminal" || functionCall["name"] != "agent_response" {
		t.Fatalf("expected functionCall call_terminal, got %#v", assistantParts[0])
	}
	toolMsg, ok := contents[2].(map[string]any)
	if !ok || toolMsg["role"] != "user" {
		t.Fatalf("expected user functionResponse content, got %#v", contents[2])
	}
	toolParts, ok := toolMsg["parts"].([]any)
	if !ok || len(toolParts) != 1 {
		t.Fatalf("expected functionResponse parts, got %#v", toolMsg["parts"])
	}
	functionResponse, ok := toolParts[0].(map[string]any)["functionResponse"].(map[string]any)
	if !ok || functionResponse["id"] != "call_terminal" || functionResponse["name"] != "agent_response" {
		t.Fatalf("expected matching functionResponse, got %#v", toolParts[0])
	}
	nudgeMsg, ok := contents[3].(map[string]any)
	if !ok || nudgeMsg["role"] != "user" {
		t.Fatalf("expected user nudge content, got %#v", contents[3])
	}
	nudgeParts, ok := nudgeMsg["parts"].([]any)
	if !ok || len(nudgeParts) != 1 {
		t.Fatalf("expected nudge parts, got %#v", nudgeMsg["parts"])
	}
	nudgeText, ok := nudgeParts[0].(map[string]any)["text"].(string)
	if !ok || !strings.Contains(nudgeText, "cannot be called yet") {
		t.Fatalf("expected retry nudge text, got %#v", nudgeParts[0])
	}
}

func TestStreamEmitsToolCalls(t *testing.T) {
	// ChatStream now uses streaming even when tools are provided.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","id":"c1","args":{"x":2}},"thoughtSignature":"YWJj"}]}}]}` + "\n\n"))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := &streamRecorder{}
	err = client.ChatStream(context.Background(), []llm.Message{{Role: "user", Content: "start"}}, []llm.ToolSchema{
		{Name: "lookup", Parameters: map[string]any{"type": "object"}},
	}, "", rec)
	if err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].Name != "lookup" {
		t.Fatalf("expected tool call lookup, got %+v", rec.calls)
	}
	if rec.calls[0].ThoughtSignature != "YWJj" {
		t.Fatalf("expected thought signature propagated, got %q", rec.calls[0].ThoughtSignature)
	}
	if rec.calls[0].ID == "" {
		t.Fatalf("expected generated id on tool call")
	}
}

func TestFunctionCallIDGeneratedWhenMissing(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"x":2}},"thoughtSignature":"c2ln"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	msg, err := client.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, []llm.ToolSchema{{Name: "lookup", Parameters: map[string]any{"type": "object"}}}, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID == "" {
		t.Fatalf("expected generated tool call id, got %+v", msg.ToolCalls)
	}

	// ensure tool response uses the same generated id so name mapping works
	id := msg.ToolCalls[0].ID
	_, err = client.Chat(context.Background(), []llm.Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "lookup", ID: id, Args: json.RawMessage(`{"x":2}`), ThoughtSignature: "c2ln"}}},
		{Role: "tool", ToolID: id, Content: `{"result":"ok"}`},
	}, []llm.ToolSchema{{Name: "lookup", Parameters: map[string]any{"type": "object"}}}, "")
	if err != nil {
		t.Fatalf("Chat with tool response returned error: %v", err)
	}
	contents, ok := body["contents"].([]any)
	if !ok || len(contents) < 3 {
		t.Fatalf("expected contents in request, got %#v", body["contents"])
	}
	frPart := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)
	if frName := frPart["functionResponse"].(map[string]any)["name"]; frName != "lookup" {
		t.Fatalf("expected functionResponse name lookup, got %v", frName)
	}
}

func TestChatImageInlineData(t *testing.T) {
	t.Parallel()
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/png","data":"aGVsbG8="}},{"text":"done"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	ctx := llm.WithImagePrompt(context.Background(), llm.ImagePromptOptions{Size: "1K"})
	msg, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: "make an image"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if msg.Content != "done" {
		t.Fatalf("unexpected content %q", msg.Content)
	}
	if len(msg.Images) != 1 {
		t.Fatalf("expected one image, got %d", len(msg.Images))
	}
	if msg.Images[0].MIMEType != "image/png" {
		t.Fatalf("unexpected mime %q", msg.Images[0].MIMEType)
	}
	if string(msg.Images[0].Data) != "hello" {
		t.Fatalf("unexpected image data %q", string(msg.Images[0].Data))
	}
	// ensure responseModalities/imageConfig were sent when image prompt is requested
	if modes, ok := body["generationConfig"].(map[string]any); !ok || len(modes) == 0 {
		t.Fatalf("expected generationConfig in request, got %#v", body)
	}
	generationConfig := body["generationConfig"].(map[string]any)
	if modes, ok := generationConfig["responseModalities"].([]any); !ok || len(modes) != 2 {
		t.Fatalf("expected responseModalities with two entries, got %#v", generationConfig["responseModalities"])
	}
	imgCfg, ok := generationConfig["imageConfig"].(map[string]any)
	if !ok || imgCfg["imageSize"] != "1K" {
		t.Fatalf("expected imageConfig with size 1K, got %#v", generationConfig["imageConfig"])
	}
}

func TestChatWithImageAttachmentsIncludesInlineData(t *testing.T) {
	t.Parallel()
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"described"}]}}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	msg, err := client.ChatWithImageAttachments(
		context.Background(),
		[]llm.Message{{Role: "user", Content: "describe this"}},
		[]ImageAttachment{{MimeType: "image/png", Base64Data: "aGVsbG8="}},
		nil,
		"",
	)
	if err != nil {
		t.Fatalf("ChatWithImageAttachments returned error: %v", err)
	}
	if msg.Content != "described" {
		t.Fatalf("unexpected content %q", msg.Content)
	}

	contents, ok := body["contents"].([]any)
	if !ok || len(contents) == 0 {
		t.Fatalf("expected contents in request, got %#v", body["contents"])
	}
	last, ok := contents[len(contents)-1].(map[string]any)
	if !ok {
		t.Fatalf("expected last content object, got %#v", contents[len(contents)-1])
	}
	parts, ok := last["parts"].([]any)
	if !ok || len(parts) < 2 {
		t.Fatalf("expected text and inline image parts, got %#v", last["parts"])
	}
	inlinePart, ok := parts[1].(map[string]any)
	if !ok {
		t.Fatalf("expected inline image part object, got %#v", parts[1])
	}
	inlineData, ok := inlinePart["inlineData"].(map[string]any)
	if !ok {
		t.Fatalf("expected inlineData block, got %#v", inlinePart)
	}
	if mime, _ := inlineData["mimeType"].(string); mime != "image/png" {
		t.Fatalf("expected mimeType image/png, got %#v", inlineData)
	}
	if data, _ := inlineData["data"].(string); data != "aGVsbG8=" {
		t.Fatalf("expected encoded image data, got %#v", inlineData)
	}
}

func TestChatStreamEmitsImages(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunk := `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/jpeg","data":"Yg=="}}]}}]}`
		_, _ = w.Write([]byte("data: " + chunk + "\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	rec := &streamRecorder{}
	ctx := llm.WithImagePrompt(context.Background(), llm.ImagePromptOptions{})
	if err := client.ChatStream(ctx, []llm.Message{{Role: "user", Content: "image please"}}, nil, "", rec); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}
	if len(rec.images) != 1 {
		t.Fatalf("expected one image, got %d", len(rec.images))
	}
	if string(rec.images[0].Data) != "b" {
		t.Fatalf("unexpected image data %q", string(rec.images[0].Data))
	}
}

func TestChatHandlesSafetyBlock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Response blocked by safety filter
		_, _ = w.Write([]byte(`{"candidates":[{"finishReason":"SAFETY","content":null}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	_, err = client.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "")
	if err == nil {
		t.Fatal("expected error for safety blocked response")
	}
	if !strings.Contains(err.Error(), "safety") {
		t.Fatalf("expected safety error, got: %v", err)
	}
}

func TestChatHandlesPromptBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Prompt blocked due to safety
		_, _ = w.Write([]byte(`{"promptFeedback":{"blockReason":"SAFETY"},"candidates":[]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	_, err = client.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "")
	if err == nil {
		t.Fatal("expected error for prompt blocked response")
	}
	if !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected blocked error, got: %v", err)
	}
}

func TestChatHandlesEmptyContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Response with nil content (can happen in streaming intermediate chunks)
		_, _ = w.Write([]byte(`{"candidates":[{"content":null,"finishReason":"STOP"}]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	msg, err := client.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned unexpected error: %v", err)
	}
	// Empty content should not be an error - just return empty message
	if msg.Role != "assistant" {
		t.Fatalf("expected assistant role, got: %s", msg.Role)
	}
}

// TestStreamHandlesIntermediateEmptyChunks verifies that ChatStream tolerates
// streaming responses that include intermediate chunks with empty candidates
// or nil content, which is normal behavior when Gemini responds after tool calls.
func TestStreamHandlesIntermediateEmptyChunks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			// Intermediate chunk with empty candidates (happens between tool response and final answer)
			`{"candidates":[]}`,
			// Intermediate chunk with nil content
			`{"candidates":[{"content":null}]}`,
			// Intermediate chunk with empty parts
			`{"candidates":[{"content":{"role":"model","parts":[]}}]}`,
			// Final response with actual content
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"Here is your answer!"}]},"finishReason":"STOP"}]}`,
		}
		for _, c := range chunks {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(srv.Close)

	client, err := New(config.GoogleConfig{APIKey: "k", Model: "m", BaseURL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := &streamRecorder{}
	err = client.ChatStream(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, "", rec)
	if err != nil {
		t.Fatalf("ChatStream returned unexpected error: %v", err)
	}

	got := strings.Join(rec.deltas, "")
	if got != "Here is your answer!" {
		t.Fatalf("expected final content, got %q", got)
	}
}
