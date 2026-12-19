package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	rs "github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"manifold/internal/config"
	"manifold/internal/llm"
)

type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	clone.Host = t.target.Host
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func openAICloudTestClient(serverURL string) (*http.Client, error) {
	target, err := url.Parse(serverURL)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 2 * time.Second}).DialContext
	return &http.Client{Transport: rewriteTransport{target: target, base: transport}}, nil
}

func TestClientDefaultsToResponsesAPI(t *testing.T) {
	t.Parallel()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: config.OpenAIAPIV1BaseURL, Model: "m"}, nil)
	if cli.api != "responses" {
		t.Fatalf("expected default api responses, got %q", cli.api)
	}
}

func TestNewDoesNotMutateProvidedHTTPClientTransport(t *testing.T) {
	t.Parallel()

	transport := http.DefaultTransport
	client := &http.Client{
		Transport: transport,
		Timeout:   time.Second,
	}

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: "http://localhost:8000", Model: "m"}, client)

	if client.Transport != transport {
		t.Fatalf("expected original client transport to be unchanged")
	}
	if cli.httpClient == client {
		t.Fatalf("expected self-hosted wrapper to use a client copy")
	}
	if cli.httpClient.Timeout != client.Timeout {
		t.Fatalf("expected copied client to preserve timeout")
	}
	if _, ok := cli.httpClient.Transport.(*sseTransportWrapper); !ok {
		t.Fatalf("expected copied client to use SSE transport wrapper, got %T", cli.httpClient.Transport)
	}
}

func TestNewCodexAccountInstallsCompatibilityTransport(t *testing.T) {
	t.Parallel()

	baseTransport := codexRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request to %s", req.URL)
		return nil, nil
	})
	baseClient := &http.Client{Transport: baseTransport, Timeout: time.Second}
	cli := New(config.OpenAIConfig{
		BaseURL:      config.CodexBackendBaseURL,
		Model:        "gpt-5.6-luna",
		API:          "responses",
		CodexAccount: true,
	}, baseClient)

	if !cli.codexAccount {
		t.Fatal("expected Codex account mode")
	}
	if cli.isSelfHosted() {
		t.Fatal("Codex account backend must not use self-hosted request behavior")
	}
	if cli.SupportsTokenization() || cli.Tokenizer(nil) != nil {
		t.Fatal("Codex account backend must not probe unsupported tokenization endpoints")
	}
	if _, ok := baseClient.Transport.(codexRoundTripFunc); !ok {
		t.Fatalf("New mutated the caller's HTTP client transport: %T", baseClient.Transport)
	}
	sse, ok := cli.httpClient.Transport.(*sseTransportWrapper)
	if !ok {
		t.Fatalf("outer transport = %T, want SSE wrapper", cli.httpClient.Transport)
	}
	if _, ok := sse.inner.(*codexTransport); !ok {
		t.Fatalf("inner transport = %T, want Codex compatibility transport", sse.inner)
	}
}

func TestChatWithOptions_ServerReturnsChoice(t *testing.T) {
	// Start a test server that mimics minimal OpenAI Chat Completion response.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Minimal response: one choice with a message containing content
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello","tool_calls":[]}}]}`))
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}
	cli := New(c, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	msg, err := cli.ChatWithOptions(ctx, []llm.Message{{Role: "user", Content: "hi"}}, nil, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg.Content != "hello" {
		t.Fatalf("expected hello, got %q", msg.Content)
	}
}

func TestSelfHostedChatUsesReturnedUsageWithoutTokenizeFallback(t *testing.T) {
	t.Parallel()

	chatCalls := 0
	tokenizeCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			chatCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello","tool_calls":[]}}],"usage":{"prompt_tokens":12,"completion_tokens":4,"total_tokens":16}}`))
		case "/tokenize":
			tokenizeCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	msg, err := cli.Chat(ctx, []llm.Message{{Role: "user", Content: "hi"}}, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg.Content != "hello" {
		t.Fatalf("expected hello, got %q", msg.Content)
	}
	if chatCalls != 1 {
		t.Fatalf("expected one chat completion call, got %d", chatCalls)
	}
	if tokenizeCalls != 0 {
		t.Fatalf("expected no tokenize fallback when usage is present, got %d calls", tokenizeCalls)
	}
}

func TestChatWithOptions_AppendsWebSearchOptions(t *testing.T) {
	var payload map[string]any
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello","tool_calls":[]}}]}`))
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	httpClient, err := openAICloudTestClient(srv.URL)
	if err != nil {
		t.Fatalf("test client: %v", err)
	}
	c := config.OpenAIConfig{APIKey: "test", BaseURL: "https://api.openai.com/v1", Model: "gpt-5-search-api", API: "completions"}
	cli := New(c, httpClient)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = cli.ChatWithOptions(ctx, []llm.Message{{Role: "user", Content: "hi"}}, []llm.ToolSchema{{
		Name:        "run_cli",
		Description: "Execute a command",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{"cmd": map[string]any{"type": "string"}}},
	}}, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tools, ok := payload["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("expected one regular tool payload, got %#v", payload["tools"])
	}
	webSearchOptions, ok := payload["web_search_options"].(map[string]any)
	if !ok {
		t.Fatalf("expected web_search_options in payload, got %#v", payload)
	}
	if webSearchOptions["search_context_size"] != "medium" {
		t.Fatalf("expected default search_context_size=medium, got %#v", webSearchOptions)
	}
}

func TestChatWithOptionsNilToolsOmitsNativeWebSearch(t *testing.T) {
	var payload map[string]any
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello","tool_calls":[]}}]}`))
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	httpClient, err := openAICloudTestClient(srv.URL)
	if err != nil {
		t.Fatalf("test client: %v", err)
	}
	c := config.OpenAIConfig{APIKey: "test", BaseURL: "https://api.openai.com/v1", Model: "gpt-5-search-api", API: "completions"}
	cli := New(c, httpClient)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = cli.ChatWithOptions(ctx, []llm.Message{{Role: "user", Content: "hi"}}, nil, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := payload["tools"]; ok {
		t.Fatalf("expected no tools payload, got %#v", payload["tools"])
	}
	if _, ok := payload["web_search_options"]; ok {
		t.Fatalf("expected no native web search options, got %#v", payload["web_search_options"])
	}
}

func TestChatResponses_AppendsNativeWebSearchTool(t *testing.T) {
	var payload map[string]any
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","output":[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}}`))
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	httpClient, err := openAICloudTestClient(srv.URL)
	if err != nil {
		t.Fatalf("test client: %v", err)
	}
	c := config.OpenAIConfig{APIKey: "test", BaseURL: "https://api.openai.com/v1", Model: "gpt-5.4", API: "responses"}
	cli := New(c, httpClient)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = cli.ChatWithOptions(ctx, []llm.Message{{Role: "user", Content: "hi"}}, []llm.ToolSchema{{Name: "run_cli", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}}, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tools, ok := payload["tools"].([]any)
	if !ok || len(tools) != 2 {
		t.Fatalf("expected function tool plus native web_search, got %#v", payload["tools"])
	}
	seenWebSearch := false
	for _, item := range tools {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if obj["type"] == "web_search" {
			seenWebSearch = true
		}
	}
	if !seenWebSearch {
		t.Fatalf("expected responses payload to include native web_search, got %#v", tools)
	}
}

func TestCompactResponses(t *testing.T) {
	var gotModel string
	var gotInput []any
	var gotAssistantID string
	var gotToolCallID string

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses/compact" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if v, ok := payload["model"].(string); ok {
			gotModel = v
		}
		if v, ok := payload["input"].([]any); ok {
			gotInput = v
			for _, item := range v {
				obj, ok := item.(map[string]any)
				if !ok {
					continue
				}
				typ, _ := obj["type"].(string)
				role, _ := obj["role"].(string)
				if gotAssistantID == "" && (typ == "message" || role == "assistant") {
					if id, ok := obj["id"].(string); ok && id != "" {
						gotAssistantID = id
					}
				}
				if gotToolCallID == "" && (typ == "function_call_output" || obj["call_id"] != nil) {
					if callID, ok := obj["call_id"].(string); ok && callID != "" {
						gotToolCallID = callID
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cmp_1","object":"response.compaction","created_at":1,"output":[{"type":"message","id":"retained","role":"user","status":"completed","content":[{"type":"input_text","text":"keep this request"}]},{"type":"compaction","id":"c1","encrypted_content":"enc"}]}`))
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "responses"}
	cli := New(c, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	item, err := cli.Compact(ctx, []llm.Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi there", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "run", Args: json.RawMessage(`{"cmd":"ls"}`)}}},
		{Role: "tool", Content: "result", ToolID: "call_1"},
	}, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.EncryptedContent != "enc" {
		t.Fatalf("expected encrypted content, got %q", item.EncryptedContent)
	}
	continuation, _ := adaptResponsesInputWithLimit([]llm.Message{
		{Role: "assistant", Compaction: item},
		{Role: "user", Content: "follow-up"},
	}, 0)
	chained, _ := buildCompactionInputWithLimit([]llm.Message{{Role: "user", Content: "follow-up"}}, item, 0)
	for _, next := range [][]rs.ResponseInputItemUnionParam{continuation, chained} {
		wire, err := json.Marshal(next)
		if err != nil {
			t.Fatal(err)
		}
		var items []struct{ ID string }
		if err := json.Unmarshal(wire, &items); err != nil {
			t.Fatal(err)
		}
		if len(items) != 3 || items[0].ID != "retained" || items[1].ID != "c1" {
			t.Fatalf("expected the full ordered compacted window followed by the new user turn: %s", wire)
		}
	}

	if gotModel != "m" {
		t.Fatalf("expected model m, got %q", gotModel)
	}
	if len(gotInput) != 4 {
		t.Fatalf("expected 4 input items, got %d", len(gotInput))
	}
	first, ok := gotInput[0].(map[string]any)
	if !ok {
		t.Fatalf("expected input object, got %#v", gotInput[0])
	}
	if first["role"] != "user" {
		t.Fatalf("expected user role, got %#v", first["role"])
	}
	if gotAssistantID == "" {
		t.Fatalf("expected assistant id in compaction input")
	}
	if !strings.HasPrefix(gotAssistantID, "msg_") {
		t.Fatalf("expected assistant id to start with msg_, got %q", gotAssistantID)
	}
	if gotToolCallID == "" {
		t.Fatalf("expected tool call id in compaction input")
	}
	if !strings.HasPrefix(gotToolCallID, "call_") {
		t.Fatalf("expected tool call id to start with call_, got %q", gotToolCallID)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if firstNonEmpty("", "a", "b") != "a" {
		t.Fatalf("unexpected firstNonEmpty")
	}
}

func TestNormalizeSelfHostedChatMessages_MergesSystemToFront(t *testing.T) {
	in := []llm.Message{
		{Role: "user", Content: "u1"},
		{Role: "system", Content: "s1"},
		{Role: "assistant", Content: "a1"},
		{Role: "system", Content: "s2"},
		{Role: "user", Content: "u2"},
	}

	out := normalizeSelfHostedChatMessages(in)
	if len(out) != 4 {
		t.Fatalf("expected 4 messages after system merge, got %d", len(out))
	}
	if out[0].Role != "system" {
		t.Fatalf("expected first role system, got %q", out[0].Role)
	}
	if out[0].Content != "s1\n\ns2" {
		t.Fatalf("unexpected merged system content: %q", out[0].Content)
	}
	if out[1].Role != "user" || out[1].Content != "u1" {
		t.Fatalf("unexpected message ordering at index 1: %#v", out[1])
	}
	if out[2].Role != "assistant" || out[2].Content != "a1" {
		t.Fatalf("unexpected message ordering at index 2: %#v", out[2])
	}
	if out[3].Role != "user" || out[3].Content != "u2" {
		t.Fatalf("unexpected message ordering at index 3: %#v", out[3])
	}
}

func TestNormalizeSelfHostedChatMessages_NoSystemPreservesOrder(t *testing.T) {
	in := []llm.Message{{Role: "user", Content: "u1"}, {Role: "assistant", Content: "a1"}}
	out := normalizeSelfHostedChatMessages(in)
	if len(out) != len(in) {
		t.Fatalf("expected same length, got %d", len(out))
	}
	for i := range in {
		if out[i].Role != in[i].Role || out[i].Content != in[i].Content {
			t.Fatalf("expected order/content preserved at %d: got %#v want %#v", i, out[i], in[i])
		}
	}
}

func TestExtractReasoningSummary_TopLevelSummaryAliasRemoved(t *testing.T) {
	extra := map[string]any{"summary": "auto", "temperature": 0.2}
	got, ok := extractReasoningSummary(extra)
	if !ok {
		t.Fatalf("expected ok")
	}
	if got != shared.ReasoningSummary("auto") {
		t.Fatalf("expected auto, got %q", got)
	}
	if _, exists := extra["summary"]; exists {
		t.Fatalf("expected summary to be removed from extra")
	}
	if _, exists := extra["temperature"]; !exists {
		t.Fatalf("expected unrelated extra keys to remain")
	}
}

func TestAdaptResponsesInputFiltersOrphanToolOutputs(t *testing.T) {
	input, _ := adaptResponsesInputWithLimit([]llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "fetch", Args: []byte(`{"url":"https://example.com"}`)}}},
		{Role: "tool", ToolID: "call_1", Content: `{"ok":true}`},
		{Role: "tool", ToolID: "call_orphan", Content: `{"ok":false}`},
	}, 0)

	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "call_1") {
		t.Fatalf("expected input to include call_1, got: %s", s)
	}
	if strings.Contains(s, "call_orphan") {
		t.Fatalf("expected input to omit orphan tool output, got: %s", s)
	}
}

// By default the adapter passes tool output through unchanged: tool results
// are bounded exactly once at the engine boundary.
func TestBoundedResponsesToolOutputPassesThroughByDefault(t *testing.T) {
	blob := strings.Repeat("x", 100_000)
	input, _ := adaptResponsesInputWithLimit([]llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "fetch", Args: []byte(`{"url":"https://example.com"}`)}}},
		{Role: "tool", ToolID: "call_1", Content: blob},
	}, defaultResponsesContextPolicy("gpt-5").ToolOutputMaxChars)

	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	s := string(raw)
	if strings.Contains(s, "TRUNCATED") {
		t.Fatalf("expected no adapter-level truncation by default, got marker in: %s", s[:200])
	}
	if !strings.Contains(s, blob) {
		t.Fatal("expected full tool output to be forwarded")
	}
}

func TestBoundedResponsesToolOutputKeepsEmptyAsJSONObj(t *testing.T) {
	if got := boundedResponsesToolOutputWithLimit("   ", 0); got != "{}" {
		t.Fatalf("expected {}, got %q", got)
	}
}

func TestResponsesPolicyToolOutputOverrideIsOptIn(t *testing.T) {
	p := defaultResponsesContextPolicy("gpt-5")
	if p.ToolOutputMaxChars != 0 {
		t.Fatalf("expected no default adapter clip, got %d", p.ToolOutputMaxChars)
	}
	p.applyOverrides(map[string]any{"tool_output_token_limit": 500}, "gpt-5")
	if p.ToolOutputMaxChars != 2000 {
		t.Fatalf("expected explicit token override to enable clipping at 2000 chars, got %d", p.ToolOutputMaxChars)
	}
	q := defaultResponsesContextPolicy("gpt-5")
	q.applyOverrides(map[string]any{"tool_output_char_limit": 100}, "gpt-5")
	if q.ToolOutputMaxChars != 1024 {
		t.Fatalf("expected explicit char override floored at 1024, got %d", q.ToolOutputMaxChars)
	}
}

func TestAdaptResponsesInputWithLimitTruncatesToCustomCap(t *testing.T) {
	input, _ := adaptResponsesInputWithLimit([]llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "fetch", Args: []byte(`{"url":"https://example.com"}`)}}},
		{Role: "tool", ToolID: "call_1", Content: strings.Repeat("x", 5_000)},
	}, 2_048)

	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "TRUNCATED: tool output exceeded provider tool_output_char_limit") {
		t.Fatalf("expected truncation marker in tool output, got: %s", s)
	}
}

func TestAdaptResponsesInputPreservesEncryptedReasoningBeforeToolCall(t *testing.T) {
	t.Parallel()

	signature := `{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":"encrypted","status":"completed"}`
	input, _ := adaptResponsesInputWithLimit([]llm.Message{{
		Role:             "assistant",
		ThoughtSignature: signature,
		ToolCalls: []llm.ToolCall{{
			ID:   "call_1",
			Name: "lookup",
			Args: json.RawMessage(`{"query":"x"}`),
		}},
	}}, 2_048)
	if len(input) != 2 {
		t.Fatalf("input length = %d, want reasoning plus function call", len(input))
	}
	reasoningJSON, err := json.Marshal(input[0])
	if err != nil {
		t.Fatalf("marshal reasoning item: %v", err)
	}
	var reasoning map[string]any
	if err := json.Unmarshal(reasoningJSON, &reasoning); err != nil {
		t.Fatalf("decode reasoning item: %v", err)
	}
	if reasoning["type"] != "reasoning" || reasoning["id"] != "rs_1" || reasoning["encrypted_content"] != "encrypted" {
		t.Fatalf("unexpected reasoning item: %#v", reasoning)
	}
	callJSON, err := json.Marshal(input[1])
	if err != nil {
		t.Fatalf("marshal function call: %v", err)
	}
	if !strings.Contains(string(callJSON), `"call_id":"call_1"`) {
		t.Fatalf("reasoning item was not ordered before function call: %s", callJSON)
	}
}

func TestAdaptResponsesInputIgnoresOtherProviderThoughtSignature(t *testing.T) {
	t.Parallel()

	input, _ := adaptResponsesInputWithLimit([]llm.Message{{
		Role:             "assistant",
		ThoughtSignature: `[{"type":"thinking","signature":"anthropic-signature"}]`,
		ToolCalls:        []llm.ToolCall{{ID: "call_1", Name: "lookup", Args: json.RawMessage(`{}`)}},
	}}, 2_048)
	if len(input) != 1 {
		t.Fatalf("input length = %d, want only function call", len(input))
	}
}

func TestResponsesStreamCapturesEncryptedReasoningSignature(t *testing.T) {
	t.Parallel()

	var event rs.ResponseOutputItemDoneEvent
	raw := `{"type":"response.output_item.done","output_index":0,"sequence_number":1,"item":{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":"encrypted","status":"completed"}}`
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	state := newResponsesStreamState()
	handler := &testStreamHandler{}
	state.handleOutputItemDone(event, handler)
	if len(handler.signatures) != 0 {
		t.Fatal("signature published before response completion")
	}
	state.captureCompletedReasoning(rs.ResponseCompletedEvent{}, handler)
	if len(handler.signatures) != 1 {
		t.Fatalf("thought signatures = %d, want 1", len(handler.signatures))
	}
	var signature map[string]any
	if err := json.Unmarshal([]byte(handler.signatures[0]), &signature); err != nil {
		t.Fatalf("decode thought signature: %v", err)
	}
	if signature["type"] != "reasoning" || signature["encrypted_content"] != "encrypted" {
		t.Fatalf("unexpected thought signature: %#v", signature)
	}
}

func TestSanitizeExtraFieldsRemovesContextKeys(t *testing.T) {
	clean := sanitizeExtraFields(map[string]any{
		"temperature":                   0.2,
		"context_management_enabled":    true,
		"tool_output_token_limit":       123,
		"context_overflow_retries":      4,
		"parallel_tool_calls":           true,
		"context_min_keep_messages":     6,
		"tool_output_char_limit":        2048,
		"context_input_tokens_limit":    9999,
		"context_reserve_output_tokens": 111,
	})

	if _, ok := clean["context_management_enabled"]; ok {
		t.Fatal("expected context_management_enabled to be removed")
	}
	if _, ok := clean["tool_output_token_limit"]; ok {
		t.Fatal("expected tool_output_token_limit to be removed")
	}
	if _, ok := clean["context_overflow_retries"]; ok {
		t.Fatal("expected context_overflow_retries to be removed")
	}
	if _, ok := clean["parallel_tool_calls"]; !ok {
		t.Fatal("expected non-internal fields to remain")
	}
	if _, ok := clean["temperature"]; !ok {
		t.Fatal("expected non-internal fields to remain")
	}
}

func TestTrimOldestNonSystemKeepsSystemMessages(t *testing.T) {
	trimmed := trimOldestNonSystem([]llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "u1"},
		{Role: "assistant", Content: "a1"},
		{Role: "user", Content: "u2"},
	}, 2)

	if len(trimmed) != 2 {
		t.Fatalf("expected 2 messages after trim, got %d", len(trimmed))
	}
	if trimmed[0].Role != "system" {
		t.Fatalf("expected first message to remain system, got %q", trimmed[0].Role)
	}
	if trimmed[1].Content != "u2" {
		t.Fatalf("expected newest non-system message to remain, got %q", trimmed[1].Content)
	}
}

func TestBuildCompactionInputFiltersMissingToolOutputs(t *testing.T) {
	items, _ := buildCompactionInputWithLimit([]llm.Message{
		{Role: "assistant", Content: "hi", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "run", Args: []byte(`{"cmd":"ls"}`)}}},
	}, nil, 0)

	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal compaction input: %v", err)
	}
	if strings.Contains(string(raw), "call_1") {
		t.Fatalf("expected compaction input to omit call_1 without output, got: %s", string(raw))
	}
}

// TestSelfHostedSSEHeaderInjection verifies that streaming requests to self-hosted
// mlx_lm.server backends receive the Accept: text/event-stream header.
func TestSelfHostedSSEHeaderInjection(t *testing.T) {
	var completionsAcceptHeader string
	var completionsAuthorizationHeader string
	var requestMade bool

	// Create a test server that records the Accept header from streaming requests
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestMade = true
		// Capture the Accept header specifically for /chat/completions endpoint
		if strings.Contains(r.URL.Path, "/chat/completions") {
			completionsAcceptHeader = r.Header.Get("Accept")
			completionsAuthorizationHeader = r.Header.Get("Authorization")
			t.Logf("Chat completions Accept header: %q", completionsAcceptHeader)
		}

		if strings.Contains(r.URL.Path, "/tokenize") {
			// Return a mock tokenize response
			_, _ = w.Write([]byte(`{"tokens": [1, 2, 3]}`))
			return
		}

		// Return a mock streaming response for chat completions
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"test"},"finish_reason":null}]}`))
		_, _ = w.Write([]byte("\n\n"))
		_, _ = w.Write([]byte(`data: {"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		_, _ = w.Write([]byte("\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})

	srv := httptest.NewServer(h)
	defer srv.Close()

	// Create a custom HTTP client with our wrapped transport
	httpClient := &http.Client{
		Transport: &http.Transport{},
	}

	t.Logf("Test server URL: %s", srv.URL)

	// Create client with self-hosted baseURL
	c := config.OpenAIConfig{
		APIKey:  "test",
		BaseURL: srv.URL, // This should trigger SSE header injection
		Model:   "test-model",
		API:     "completions",
	}
	cli := New(c, httpClient)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Make a streaming request
	handler := &testStreamHandler{}
	err := cli.ChatStream(ctx, []llm.Message{{Role: "user", Content: "test"}}, nil, "", handler)
	if err != nil {
		t.Logf("Stream error (may be expected for mock server): %v", err)
	}

	if !requestMade {
		t.Fatal("No request was made to the test server")
	}

	// Verify Accept header was injected for chat completions
	if completionsAcceptHeader != "text/event-stream" {
		t.Errorf("Expected Accept: text/event-stream header on /chat/completions, got %q", completionsAcceptHeader)
	}
	if completionsAuthorizationHeader != "Bearer test" {
		t.Errorf("Expected Authorization: Bearer test header on /chat/completions, got %q", completionsAuthorizationHeader)
	}
}

func TestSelfHostedSSEFallbackUsesFinalUsageChunkForMetrics(t *testing.T) {
	t.Parallel()

	model := "self-hosted-usage-model"
	totalsBefore, _ := llm.TokenTotalsForWindow(0)
	before := tokenTotalForModel(totalsBefore, model)
	var tokenizeCalls int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3,\"total_tokens\":10}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/tokenize":
			tokenizeCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: model, API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	handler := &testStreamHandler{}
	if err := cli.ChatStream(ctx, []llm.Message{{Role: "user", Content: "say hi"}}, nil, "", handler); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	totalsAfter, _ := llm.TokenTotalsForWindow(0)
	after := tokenTotalForModel(totalsAfter, model)
	if got, want := after.Prompt-before.Prompt, int64(7); got != want {
		t.Fatalf("expected prompt token delta %d, got %d", want, got)
	}
	if got, want := after.Completion-before.Completion, int64(3); got != want {
		t.Fatalf("expected completion token delta %d, got %d", want, got)
	}
	if tokenizeCalls != 0 {
		t.Fatalf("expected final usage chunk to avoid /tokenize calls, got %d", tokenizeCalls)
	}
}

func TestApplyAuthHeaderPreservesExplicitAuthorization(t *testing.T) {
	t.Parallel()

	cli := New(config.OpenAIConfig{APIKey: "configured-key", BaseURL: "http://localhost:1234/v1", Model: "m"}, &http.Client{Transport: &http.Transport{}})
	req, err := http.NewRequest(http.MethodPost, "http://localhost:1234/v1/chat/completions", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer explicit-key")

	cli.applyAuthHeader(req)

	if got := req.Header.Get("Authorization"); got != "Bearer explicit-key" {
		t.Fatalf("expected explicit Authorization header to be preserved, got %q", got)
	}
}

type testStreamHandler struct {
	deltas     []string
	thoughts   []string
	signatures []string
	videos     []llm.GeneratedVideo
}

func (h *testStreamHandler) OnDelta(content string) {
	h.deltas = append(h.deltas, content)
}

func (h *testStreamHandler) OnToolCall(tc llm.ToolCall) {
}

func (h *testStreamHandler) OnImage(llm.GeneratedImage) {
}

func (h *testStreamHandler) OnVideo(video llm.GeneratedVideo) {
	h.videos = append(h.videos, video)
}

func (h *testStreamHandler) OnThoughtSummary(summary string) {
	h.thoughts = append(h.thoughts, summary)
}

func (h *testStreamHandler) OnThoughtSignature(signature string) {
	h.signatures = append(h.signatures, signature)
}

func tokenTotalForModel(totals []llm.TokenTotal, model string) llm.TokenTotal {
	for _, total := range totals {
		if total.Model == model {
			return total
		}
	}
	return llm.TokenTotal{Model: model}
}

func TestSelfHostedChatStripsTaggedThoughtContent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"<|channel>thought\nThe user wants a haiku.\nI should keep it short.\n<channel|>Green leaves in the wind,\nGolden sun warms the cold earth,\nWinter fades away.","tool_calls":[]}}]}`))
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	msg, err := cli.Chat(ctx, []llm.Message{{Role: "user", Content: "write a haiku"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}

	if strings.Contains(msg.Content, selfHostedThoughtStartMarker) {
		t.Fatalf("expected tagged thought marker to be stripped, got %q", msg.Content)
	}
	if strings.Contains(msg.Content, selfHostedThoughtEndMarker) {
		t.Fatalf("expected closing thought marker to be stripped, got %q", msg.Content)
	}
	if got, want := msg.Content, "Green leaves in the wind,\nGolden sun warms the cold earth,\nWinter fades away."; got != want {
		t.Fatalf("unexpected visible content:\nwant: %q\n got: %q", want, got)
	}
}

func TestSelfHostedChatStreamParsesTaggedThoughtContent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"<|chan\"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"nel>thought\\nThe user wants a haiku.\\nI should keep it short.\\n<chan\"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"nel|>Green leaves in the wind,\\nGolden sun warms the cold earth,\\nWinter fades away.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	handler := &testStreamHandler{}
	if err := cli.ChatStream(ctx, []llm.Message{{Role: "user", Content: "write a haiku"}}, nil, "", handler); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	if got, want := strings.Join(handler.deltas, ""), "Green leaves in the wind,\nGolden sun warms the cold earth,\nWinter fades away."; got != want {
		t.Fatalf("unexpected streamed visible content:\nwant: %q\n got: %q", want, got)
	}
	if len(handler.thoughts) == 0 {
		t.Fatal("expected thought summaries to be emitted")
	}
	lastThought := handler.thoughts[len(handler.thoughts)-1]
	if got, want := lastThought, "The user wants a haiku.\nI should keep it short.\n"; got != want {
		t.Fatalf("unexpected thought summary:\nwant: %q\n got: %q", want, got)
	}
	if strings.Contains(strings.Join(handler.deltas, ""), selfHostedThoughtStartMarker) {
		t.Fatal("visible stream should not contain tagged thought markers")
	}
}

func TestSelfHostedChatStripsThinkBlockContent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"<think>Need a short answer.\nKeep it direct.</think>Visible answer.","tool_calls":[]}}]}`))
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	msg, err := cli.Chat(ctx, []llm.Message{{Role: "user", Content: "say hi"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}

	if strings.Contains(msg.Content, selfHostedThinkStartMarker) || strings.Contains(msg.Content, selfHostedThinkEndMarker) {
		t.Fatalf("expected think markers to be stripped, got %q", msg.Content)
	}
	if got, want := msg.Content, "Visible answer."; got != want {
		t.Fatalf("unexpected visible content:\nwant: %q\n got: %q", want, got)
	}
}

func TestSelfHostedChatStreamParsesThinkBlocks(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"<th\"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ink>Need a short answer.\\nKeep it direct.</th\"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ink>Visible answer.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	handler := &testStreamHandler{}
	if err := cli.ChatStream(ctx, []llm.Message{{Role: "user", Content: "say hi"}}, nil, "", handler); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	if got, want := strings.Join(handler.deltas, ""), "Visible answer."; got != want {
		t.Fatalf("unexpected streamed visible content:\nwant: %q\n got: %q", want, got)
	}
	if len(handler.thoughts) == 0 {
		t.Fatal("expected think block summary to be emitted")
	}
	lastThought := handler.thoughts[len(handler.thoughts)-1]
	if got, want := lastThought, "Need a short answer.\nKeep it direct."; got != want {
		t.Fatalf("unexpected thought summary:\nwant: %q\n got: %q", want, got)
	}
	joined := strings.Join(handler.deltas, "")
	if strings.Contains(joined, selfHostedThinkStartMarker) || strings.Contains(joined, selfHostedThinkEndMarker) {
		t.Fatal("visible stream should not contain think block markers")
	}
}

func TestSelfHostedChatStreamUsesMessageReasoningContent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"message\":{\"reasoning_content\":\"First reasoning pass\",\"content\":\"Visible answer.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	handler := &testStreamHandler{}
	if err := cli.ChatStream(ctx, []llm.Message{{Role: "user", Content: "say hi"}}, nil, "", handler); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	if got, want := strings.Join(handler.deltas, ""), "Visible answer."; got != want {
		t.Fatalf("unexpected streamed visible content:\nwant: %q\n got: %q", want, got)
	}
	if len(handler.thoughts) == 0 {
		t.Fatal("expected reasoning_content to be emitted as thought summary")
	}
	if got, want := handler.thoughts[len(handler.thoughts)-1], "First reasoning pass"; got != want {
		t.Fatalf("unexpected reasoning summary:\nwant: %q\n got: %q", want, got)
	}
}

func TestSelfHostedChatStreamAccumulatesReasoningContentTokens(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Thinking \"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"through \"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"the answer\",\"content\":\"Visible answer.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case "/tokenize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tokens":[1,2,3]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test", BaseURL: srv.URL, Model: "m", API: "completions"}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	handler := &testStreamHandler{}
	if err := cli.ChatStream(ctx, []llm.Message{{Role: "user", Content: "say hi"}}, nil, "", handler); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}

	if got, want := strings.Join(handler.deltas, ""), "Visible answer."; got != want {
		t.Fatalf("unexpected streamed visible content:\nwant: %q\n got: %q", want, got)
	}
	if len(handler.thoughts) < 3 {
		t.Fatalf("expected incremental thought updates, got %d", len(handler.thoughts))
	}
	if got, want := handler.thoughts[len(handler.thoughts)-1], "Thinking through the answer"; got != want {
		t.Fatalf("unexpected accumulated reasoning summary:\nwant: %q\n got: %q", want, got)
	}
}

func TestChatImageGeneration(t *testing.T) {
	t.Parallel()
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"aGVsbG8="}]}`))
	}))
	t.Cleanup(srv.Close)

	client := New(config.OpenAIConfig{
		APIKey:  "k",
		Model:   "gpt-image-1.5",
		BaseURL: srv.URL,
		ExtraParams: map[string]any{
			"size":             "2048x2048",
			"quality":          "high",
			"n":                "2",
			"reasoning_effort": "medium",
			"prompt_cache_key": "manifold-",
			"custom":           "kept",
		},
	}, srv.Client())

	ctx := llm.WithImagePrompt(context.Background(), llm.ImagePromptOptions{Size: "1K"})
	msg, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: "draw a cat"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if gotPath != "/images/generations" {
		t.Fatalf("expected image generation path, got %q", gotPath)
	}
	if len(msg.Images) != 1 || string(msg.Images[0].Data) != "hello" {
		t.Fatalf("unexpected images: %+v", msg.Images)
	}
	if msg.Content == "" {
		t.Fatalf("expected content hint for image generation")
	}
	if prompt, ok := gotBody["prompt"].(string); !ok || !strings.Contains(prompt, "cat") {
		t.Fatalf("expected prompt forwarded, got %#v", gotBody["prompt"])
	}
	if size, _ := gotBody["size"].(string); size != "2048x2048" {
		t.Fatalf("expected configured image size, got %#v", gotBody["size"])
	}
	if quality, _ := gotBody["quality"].(string); quality != "high" {
		t.Fatalf("expected configured image quality, got %#v", gotBody["quality"])
	}
	if n, _ := gotBody["n"].(float64); n != 2 {
		t.Fatalf("expected configured image count, got %#v", gotBody["n"])
	}
	if _, ok := gotBody["reasoning_effort"]; ok {
		t.Fatalf("did not expect chat-only reasoning_effort on image request: %#v", gotBody)
	}
	if _, ok := gotBody["prompt_cache_key"]; ok {
		t.Fatalf("did not expect prompt_cache_key on image request: %#v", gotBody)
	}
	if _, ok := gotBody["custom"]; ok {
		t.Fatalf("did not expect unknown extra params on image request: %#v", gotBody)
	}
}

func TestChatWithVideoGenerationPollsAndDownloadsContent(t *testing.T) {
	t.Parallel()

	postCalls := 0
	pollCalls := 0
	contentCalls := 0
	var authHeaders []string
	serverURL := ""
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/videos":
			if r.Method != http.MethodPost {
				t.Fatalf("expected POST /videos, got %s", r.Method)
			}
			postCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"job-123","polling_url":"` + serverURL + `/videos/job-123","status":"pending"}`))
		case "/videos/job-123":
			if r.Method != http.MethodGet {
				t.Fatalf("expected GET poll, got %s", r.Method)
			}
			pollCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed","unsigned_urls":["` + serverURL + `/videos/job-123/content?index=0"]}`))
		case "/videos/job-123/content":
			if r.Method != http.MethodGet {
				t.Fatalf("expected GET content, got %s", r.Method)
			}
			contentCalls++
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("video-bytes"))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})
	srv := httptest.NewServer(handler)
	serverURL = srv.URL
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test-key", BaseURL: srv.URL, Model: "video-model", API: "completions", ExtraParams: map[string]any{"poll_interval_ms": 1, "max_poll_attempts": 2}}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	msg, err := cli.Chat(llm.WithVideoPrompt(ctx, llm.VideoPromptOptions{}), []llm.Message{{Role: "user", Content: "make a movie"}}, nil, "")
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if msg.Content != "Generated video" {
		t.Fatalf("expected Generated video content, got %q", msg.Content)
	}
	if len(msg.Videos) != 1 {
		t.Fatalf("expected one video, got %+v", msg.Videos)
	}
	if string(msg.Videos[0].Data) != "video-bytes" {
		t.Fatalf("unexpected video bytes: %q", string(msg.Videos[0].Data))
	}
	if msg.Videos[0].MIMEType != "video/mp4" {
		t.Fatalf("unexpected video mime: %q", msg.Videos[0].MIMEType)
	}
	if msg.Videos[0].URL != srv.URL+"/videos/job-123/content?index=0" {
		t.Fatalf("unexpected video url: %q", msg.Videos[0].URL)
	}
	if postCalls != 1 || pollCalls != 1 || contentCalls != 1 {
		t.Fatalf("unexpected call counts post=%d poll=%d content=%d", postCalls, pollCalls, contentCalls)
	}
	for _, auth := range authHeaders {
		if auth != "Bearer test-key" {
			t.Fatalf("expected auth header on all requests, got %q", auth)
		}
	}
}

func TestStreamVideoChatResultEmitsVideo(t *testing.T) {
	t.Parallel()

	serverURL := ""
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/videos":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"polling_url":"` + serverURL + `/videos/job-1"}`))
		case "/videos/job-1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed","unsigned_urls":["` + serverURL + `/videos/job-1/content"]}`))
		case "/videos/job-1/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("stream-video"))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})
	srv := httptest.NewServer(handler)
	serverURL = srv.URL
	defer srv.Close()

	cli := New(config.OpenAIConfig{APIKey: "test-key", BaseURL: srv.URL, Model: "video-model", API: "completions", ExtraParams: map[string]any{"poll_interval_ms": 1, "max_poll_attempts": 2}}, srv.Client())
	h := &testStreamHandler{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := cli.ChatStream(llm.WithVideoPrompt(ctx, llm.VideoPromptOptions{}), []llm.Message{{Role: "user", Content: "make a movie"}}, nil, "", h); err != nil {
		t.Fatalf("ChatStream returned error: %v", err)
	}
	if len(h.deltas) != 1 || h.deltas[0] != "Generated video" {
		t.Fatalf("unexpected deltas: %+v", h.deltas)
	}
	if len(h.videos) != 1 || string(h.videos[0].Data) != "stream-video" {
		t.Fatalf("unexpected videos: %+v", h.videos)
	}
}

func TestExtractReasoningEffort(t *testing.T) {
	t.Parallel()
	t.Run("extracts and strips string values", func(t *testing.T) {
		extra := map[string]any{
			"reasoning_effort": "medium",
			"other":            "keep",
		}
		val, ok := extractReasoningEffort(extra)
		if !ok {
			t.Fatal("expected reasoning effort to be extracted")
		}
		if val != shared.ReasoningEffort("medium") {
			t.Fatalf("unexpected effort value: %v", val)
		}
		if _, exists := extra["reasoning_effort"]; exists {
			t.Fatal("reasoning_effort should have been removed from extra params")
		}
		if extra["other"] != "keep" {
			t.Fatal("other fields should remain untouched")
		}
	})

	t.Run("removes invalid types without setting field", func(t *testing.T) {
		extra := map[string]any{"reasoning_effort": 123}
		if _, ok := extractReasoningEffort(extra); ok {
			t.Fatal("expected invalid type to be ignored")
		}
		if _, exists := extra["reasoning_effort"]; exists {
			t.Fatal("invalid reasoning_effort entries should still be removed")
		}
	})

	t.Run("ignores when not provided", func(t *testing.T) {
		extra := map[string]any{"foo": "bar"}
		if _, ok := extractReasoningEffort(extra); ok {
			t.Fatal("unexpected extraction when key is missing")
		}
	})

	t.Run("extracts nested reasoning.effort and preserves other fields", func(t *testing.T) {
		extra := map[string]any{
			"reasoning": map[string]any{
				"effort":  "high",
				"summary": "auto",
			},
			"other": "keep",
		}
		val, ok := extractReasoningEffort(extra)
		if !ok {
			t.Fatal("expected nested reasoning.effort to be extracted")
		}
		if val != shared.ReasoningEffort("high") {
			t.Fatalf("unexpected effort value: %v", val)
		}
		rm, exists := extra["reasoning"].(map[string]any)
		if !exists {
			t.Fatal("expected reasoning map to remain for summary")
		}
		if _, hasEffort := rm["effort"]; hasEffort {
			t.Fatal("expected effort to be removed from reasoning map")
		}
		if rm["summary"] != "auto" {
			t.Fatal("expected summary to remain in reasoning map")
		}
		if extra["other"] != "keep" {
			t.Fatal("other fields should remain untouched")
		}
	})

	t.Run("top-level effort wins over nested reasoning.effort", func(t *testing.T) {
		extra := map[string]any{
			"reasoning_effort": "medium",
			"reasoning": map[string]any{
				"effort":  "low",
				"summary": "auto",
			},
		}
		val, ok := extractReasoningEffort(extra)
		if !ok {
			t.Fatal("expected reasoning effort to be extracted")
		}
		if val != shared.ReasoningEffort("medium") {
			t.Fatalf("unexpected effort value: %v", val)
		}
		rm := extra["reasoning"].(map[string]any)
		if _, hasEffort := rm["effort"]; hasEffort {
			t.Fatal("expected nested effort to be removed")
		}
	})
}
