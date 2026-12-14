package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
)

type codexRoundTripFunc func(*http.Request) (*http.Response, error)

func (f codexRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type codexCapturedRequest struct {
	header http.Header
	body   map[string]any
}

func TestCodexTransportRewritesResponsesLiteRequest(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var captured codexCapturedRequest
	modelCalls := 0
	base := codexRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/backend-api/codex/models":
			modelCalls++
			if got := req.URL.Query().Get("client_version"); got != CodexProtocolClientVersion {
				t.Fatalf("client_version = %q, want %q", got, CodexProtocolClientVersion)
			}
			return codexJSONResponse(http.StatusOK, `{"models":[{"slug":"gpt-lite","use_responses_lite":true,"support_verbosity":true,"default_verbosity":"low","supports_parallel_tool_calls":true}]}`, req), nil
		case "/backend-api/codex/responses":
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			mu.Lock()
			captured = codexCapturedRequest{header: req.Header.Clone(), body: body}
			mu.Unlock()
			return codexJSONResponse(http.StatusOK, `{}`, req), nil
		default:
			t.Fatalf("unexpected path %q", req.URL.Path)
			return nil, nil
		}
	})
	transport := newCodexTransport(base, "https://chatgpt.com/backend-api/codex")

	for range 2 {
		req := newCodexRequest(t, map[string]any{
			"model":        "gpt-lite",
			"instructions": "Be useful.",
			"input": []any{
				map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "Hello"}}},
			},
			"tools": []any{
				map[string]any{"type": "function", "name": "run", "parameters": map[string]any{"type": "object"}},
			},
			"reasoning": map[string]any{"effort": "medium", "summary": "auto"},
			"stream":    true,
		})
		if _, err := transport.RoundTrip(req); err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
	}

	mu.Lock()
	got := captured
	mu.Unlock()
	if modelCalls != 1 {
		t.Fatalf("model catalog calls = %d, want 1", modelCalls)
	}
	if got.header.Get(codexResponsesLiteHeader) != "true" {
		t.Fatalf("missing %s header", codexResponsesLiteHeader)
	}
	if got.body["instructions"] != "" {
		t.Fatalf("instructions = %#v, want empty string", got.body["instructions"])
	}
	if _, exists := got.body["tools"]; exists {
		t.Fatalf("top-level tools should be omitted: %#v", got.body["tools"])
	}
	if got.body["tool_choice"] != "auto" {
		t.Fatalf("tool_choice = %#v, want auto", got.body["tool_choice"])
	}
	if got.body["parallel_tool_calls"] != false {
		t.Fatalf("parallel_tool_calls = %#v, want false", got.body["parallel_tool_calls"])
	}
	if got.body["store"] != false {
		t.Fatalf("store = %#v, want false", got.body["store"])
	}
	requireStringListContains(t, got.body["include"], "reasoning.encrypted_content")

	reasoning := requireObject(t, got.body["reasoning"])
	if reasoning["context"] != "all_turns" {
		t.Fatalf("reasoning.context = %#v, want all_turns", reasoning["context"])
	}
	text := requireObject(t, got.body["text"])
	if text["verbosity"] != "low" {
		t.Fatalf("text.verbosity = %#v, want low", text["verbosity"])
	}

	input := requireList(t, got.body["input"])
	if len(input) != 3 {
		t.Fatalf("input length = %d, want 3: %#v", len(input), input)
	}
	additionalTools := requireObject(t, input[0])
	if additionalTools["type"] != "additional_tools" || additionalTools["role"] != "developer" {
		t.Fatalf("unexpected additional_tools item: %#v", additionalTools)
	}
	if len(requireList(t, additionalTools["tools"])) != 1 {
		t.Fatalf("additional tools were not moved into input: %#v", additionalTools)
	}
	developer := requireObject(t, input[1])
	if developer["type"] != "message" || developer["role"] != "developer" {
		t.Fatalf("unexpected developer message: %#v", developer)
	}
	content := requireList(t, developer["content"])
	if requireObject(t, content[0])["text"] != "Be useful." {
		t.Fatalf("developer instructions were not preserved: %#v", developer)
	}
}

func TestCodexTransportKeepsStandardResponsesShapeForNonLiteModel(t *testing.T) {
	t.Parallel()

	var captured codexCapturedRequest
	base := codexRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/codex/models":
			return codexJSONResponse(http.StatusOK, `{"models":[{"slug":"gpt-full","use_responses_lite":false,"supports_parallel_tool_calls":true}]}`, req), nil
		case "/codex/responses":
			if err := json.NewDecoder(req.Body).Decode(&captured.body); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			captured.header = req.Header.Clone()
			return codexJSONResponse(http.StatusOK, `{}`, req), nil
		default:
			t.Fatalf("unexpected path %q", req.URL.Path)
			return nil, nil
		}
	})
	transport := newCodexTransport(base, "https://example.com/codex")
	req := newCodexRequestAt(t, "https://example.com/codex/responses", map[string]any{
		"model":        "gpt-full",
		"instructions": "Be useful.",
		"input":        []any{map[string]any{"role": "user", "content": "Hello"}},
		"tools":        []any{map[string]any{"type": "function", "name": "run"}},
	})
	if _, err := transport.RoundTrip(req); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}

	if captured.header.Get(codexResponsesLiteHeader) != "" {
		t.Fatalf("non-Lite request unexpectedly has %s", codexResponsesLiteHeader)
	}
	if captured.body["instructions"] != "Be useful." {
		t.Fatalf("instructions changed: %#v", captured.body["instructions"])
	}
	if len(requireList(t, captured.body["tools"])) != 1 {
		t.Fatalf("top-level tools changed: %#v", captured.body["tools"])
	}
	if captured.body["parallel_tool_calls"] != true {
		t.Fatalf("parallel_tool_calls = %#v, want true", captured.body["parallel_tool_calls"])
	}
	input := requireList(t, captured.body["input"])
	if len(input) != 1 {
		t.Fatalf("input was prefixed for non-Lite model: %#v", input)
	}
}

func TestCodexTransportFallsBackForKnownLiteModelsWhenCatalogFails(t *testing.T) {
	t.Parallel()

	var captured codexCapturedRequest
	base := codexRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/codex/models":
			return codexJSONResponse(http.StatusServiceUnavailable, `{"error":"unavailable"}`, req), nil
		case "/codex/responses":
			if err := json.NewDecoder(req.Body).Decode(&captured.body); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			captured.header = req.Header.Clone()
			return codexJSONResponse(http.StatusOK, `{}`, req), nil
		default:
			t.Fatalf("unexpected path %q", req.URL.Path)
			return nil, nil
		}
	})
	transport := newCodexTransport(base, "https://example.com/codex")
	req := newCodexRequestAt(t, "https://example.com/codex/responses", map[string]any{
		"model": "gpt-5.6-luna",
		"input": []any{map[string]any{"role": "user", "content": "Hello"}},
	})
	if _, err := transport.RoundTrip(req); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	if captured.header.Get(codexResponsesLiteHeader) != "true" {
		t.Fatalf("known Lite fallback missing %s", codexResponsesLiteHeader)
	}
	if requireObject(t, captured.body["reasoning"])["context"] != "all_turns" {
		t.Fatalf("known Lite fallback did not set all_turns: %#v", captured.body)
	}
}

func TestCodexTransportDoesNotRewriteOtherEndpoints(t *testing.T) {
	t.Parallel()

	called := false
	base := codexRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		if req.URL.Path != "/codex/responses/input_tokens" {
			t.Fatalf("unexpected path %q", req.URL.Path)
		}
		return codexJSONResponse(http.StatusOK, `{}`, req), nil
	})
	transport := newCodexTransport(base, "https://example.com/codex")
	req := newCodexRequestAt(t, "https://example.com/codex/responses/input_tokens", map[string]any{"model": "gpt-5.6-luna"})
	if _, err := transport.RoundTrip(req); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	if !called {
		t.Fatal("base transport was not called")
	}
}

func newCodexRequest(t *testing.T, payload map[string]any) *http.Request {
	t.Helper()
	return newCodexRequestAt(t, "https://chatgpt.com/backend-api/codex/responses", payload)
}

func newCodexRequestAt(t *testing.T, rawURL string, payload map[string]any) *http.Request {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func codexJSONResponse(status int, body string, req *http.Request) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
		Request:    req,
	}
}

func requireObject(t *testing.T, value any) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("value is %T, want object: %#v", value, value)
	}
	return object
}

func requireList(t *testing.T, value any) []any {
	t.Helper()
	list, ok := value.([]any)
	if !ok {
		t.Fatalf("value is %T, want list: %#v", value, value)
	}
	return list
}

func requireStringListContains(t *testing.T, value any, want string) {
	t.Helper()
	for _, item := range requireList(t, value) {
		if item == want {
			return
		}
	}
	t.Fatalf("list %#v does not contain %q", value, want)
}
