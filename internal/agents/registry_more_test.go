package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"net/http/httptest"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/tools"
	"manifold/internal/tools/agentcatalog"
	tooldiscovery "manifold/internal/tools/discovery"
)

func TestNewRegistry_PopulatesAgentFields(t *testing.T) {
	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "basekey", Model: "basemodel", BaseURL: ""}}
	list := []config.AgentConfig{{Name: "s1", Description: "desc", APIKey: "specKey", Model: "specModel", System: "mysys", EnableTools: true, ReasoningEffort: " high ", ExtraParams: map[string]any{"k": "v"}}}
	r := NewRegistry(base, list, http.DefaultClient, nil)
	a, ok := r.Get("s1")
	if !ok {
		t.Fatalf("expected s1 present")
	}
	if !strings.Contains(a.System, "mysys") {
		t.Fatalf("system prompt missing base content: %q", a.System)
	}
	if strings.Contains(a.System, "Available agents") {
		t.Fatalf("did not expect a agent catalog in the system prompt: %q", a.System)
	}
	if a.Model != "specModel" {
		t.Fatalf("unexpected model: %q", a.Model)
	}
	if a.ReasoningEffort != "high" {
		t.Fatalf("reasoning not trimmed, got %q", a.ReasoningEffort)
	}
	if !a.EnableTools {
		t.Fatalf("expected tools enabled")
	}
	if v, ok := a.ExtraParams["k"]; !ok || v != "v" {
		t.Fatalf("expected extra param present, got %#v", a.ExtraParams)
	}
}

func TestAgent_Inference_NoProvider(t *testing.T) {
	a := &Agent{}
	if _, err := a.Inference(context.TODO(), "u", nil); err == nil {
		t.Fatalf("expected error when provider nil")
	}
}

func TestAgentInferenceRefreshesToolSchemasAfterToolSearch(t *testing.T) {
	t.Parallel()

	base := tools.NewRegistry()
	webFetch := &agentToolSearchTestTool{name: "web_fetch", description: "Fetch a web page"}
	base.Register(webFetch)
	reg := tooldiscovery.NewDiscoverableRegistry(base, tooldiscovery.NewToolIndex(base.Schemas()), nil, 5)
	provider := &agentToolSearchProvider{}
	agent := &Agent{
		Model:       "test-model",
		EnableTools: true,
		provider:    provider,
		tools:       reg,
	}

	out, err := agent.Inference(context.Background(), "fetch the page", nil)
	if err != nil {
		t.Fatalf("Inference() error = %v", err)
	}
	if out != "done" {
		t.Fatalf("expected final answer, got %q", out)
	}
	if provider.calls != 3 {
		t.Fatalf("expected three model calls, got %d", provider.calls)
	}
	if !webFetch.called {
		t.Fatal("expected promoted web_fetch tool to be called")
	}
	if schemaNamesContain(provider.firstTools, "web_fetch") {
		t.Fatalf("web_fetch should be hidden before tool_search, got %#v", provider.firstTools)
	}
	if !schemaNamesContain(provider.firstTools, "tool_search") {
		t.Fatalf("tool_search should be available before promotion, got %#v", provider.firstTools)
	}
	if !schemaNamesContain(provider.secondTools, "web_fetch") {
		t.Fatalf("web_fetch should be available after tool_search, got %#v", provider.secondTools)
	}
}

func TestAgentInferenceZeroMaxStepsIsUnbounded(t *testing.T) {
	t.Parallel()

	reg := tools.NewRegistry()
	reg.Register(&agentToolSearchTestTool{name: "lookup", description: "Lookup"})
	provider := &agentUnboundedStepsProvider{}
	agent := &Agent{
		Model:       "test-model",
		EnableTools: true,
		MaxSteps:    0,
		provider:    provider,
		tools:       reg,
	}

	out, err := agent.Inference(context.Background(), "keep using tools", nil)
	if err != nil {
		t.Fatalf("Inference() error = %v", err)
	}
	if out != "done" {
		t.Fatalf("expected final answer, got %q", out)
	}
	if provider.calls != 10 {
		t.Fatalf("expected 10 model calls, got %d", provider.calls)
	}
}

type agentUnboundedStepsProvider struct {
	calls int
}

func (p *agentUnboundedStepsProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	p.calls++
	if p.calls <= 9 {
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			Name: "lookup",
			Args: json.RawMessage(`{}`),
		}}}, nil
	}
	return llm.Message{Role: "assistant", Content: "done"}, nil
}

func (p *agentUnboundedStepsProvider) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return nil
}

func TestAgentInferenceImageGenerationSendsOnlyPrompt(t *testing.T) {
	t.Parallel()

	var gotPath string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if r.URL.Path != "/images/generations" {
			http.Error(w, "unexpected chat request", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"cG5nYnl0ZXM="}]}`))
	}))
	defer server.Close()

	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "test", Model: "fallback", BaseURL: server.URL}}
	registry := NewRegistry(base, []config.AgentConfig{{
		Name:            "image-maker",
		Provider:        "openai",
		BaseURL:         server.URL,
		APIKey:          "test",
		Model:           "gpt-image-2",
		System:          "Never send this system prompt to image generation.",
		EnableTools:     true,
		ImageGeneration: true,
		ExtraParams:     map[string]any{"size": "2048x2048"},
	}}, server.Client(), nil)
	agent, ok := registry.Get("image-maker")
	if !ok {
		t.Fatal("expected image-maker agent")
	}
	out, err := agent.Inference(context.Background(), "draw a skyline", []llm.Message{
		{Role: "user", Content: "previous prompt that must be ignored"},
		{Role: "assistant", Content: "previous answer that must be ignored"},
	})
	if err != nil {
		t.Fatalf("Inference() error = %v", err)
	}
	if out != "Generated image" {
		t.Fatalf("expected generated image result, got %q", out)
	}
	if gotPath != "/images/generations" {
		t.Fatalf("expected image generation endpoint, got %q", gotPath)
	}
	if prompt, _ := gotBody["prompt"].(string); prompt != "draw a skyline" {
		t.Fatalf("expected current prompt only, got %#v", gotBody["prompt"])
	}
	if size, _ := gotBody["size"].(string); size != "2048x2048" {
		t.Fatalf("expected configured image size, got %#v", gotBody["size"])
	}
}

type agentToolSearchTestTool struct {
	name        string
	description string
	called      bool
}

func (t *agentToolSearchTestTool) Name() string { return t.name }

func (t *agentToolSearchTestTool) ToolOrigin() tools.ToolOrigin { return tools.ToolOriginMCP }

func (t *agentToolSearchTestTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.name,
		"description": t.description,
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *agentToolSearchTestTool) Call(context.Context, json.RawMessage) (any, error) {
	t.called = true
	return map[string]any{"ok": true, "tool": t.name}, nil
}

type agentToolSearchProvider struct {
	calls       int
	firstTools  []string
	secondTools []string
}

func (p *agentToolSearchProvider) Chat(_ context.Context, msgs []llm.Message, schemas []llm.ToolSchema, _ string) (llm.Message, error) {
	p.calls++
	names := llmToolSchemaNames(schemas)
	switch p.calls {
	case 1:
		p.firstTools = names
		if schemaNamesContain(names, "web_fetch") {
			return llm.Message{}, fmt.Errorf("web_fetch unexpectedly visible before search: %#v", names)
		}
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			Name: "tool_search",
			Args: json.RawMessage(`{"names":["web_fetch"]}`),
		}}}, nil
	case 2:
		p.secondTools = names
		if !schemaNamesContain(names, "web_fetch") {
			return llm.Message{}, fmt.Errorf("web_fetch not visible after search: %#v", names)
		}
		if !messagesContainToolResultID(msgs) {
			return llm.Message{}, fmt.Errorf("tool_search result was not appended with a tool call id")
		}
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			Name: "web_fetch",
			Args: json.RawMessage(`{}`),
		}}}, nil
	case 3:
		if !messagesContainToolResultID(msgs) {
			return llm.Message{}, fmt.Errorf("web_fetch result was not appended with a tool call id")
		}
		return llm.Message{Role: "assistant", Content: "done"}, nil
	default:
		return llm.Message{}, fmt.Errorf("unexpected model call %d", p.calls)
	}
}

func (p *agentToolSearchProvider) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return nil
}

func llmToolSchemaNames(schemas []llm.ToolSchema) []string {
	out := make([]string, 0, len(schemas))
	for _, schema := range schemas {
		out = append(out, schema.Name)
	}
	return out
}

func schemaNamesContain(names []string, target string) bool {
	for _, name := range names {
		if name == target {
			return true
		}
	}
	return false
}

func messagesContainToolResultID(msgs []llm.Message) bool {
	for _, msg := range msgs {
		if msg.Role == "tool" && strings.TrimSpace(msg.ToolID) != "" {
			return true
		}
	}
	return false
}

func TestImageGenerationAgentDoesNotInheritBaseOpenAIExtraParams(t *testing.T) {
	t.Parallel()

	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if r.URL.Path != "/images/generations" {
			http.Error(w, "unexpected chat request", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"cG5nYnl0ZXM="}]}`))
	}))
	defer server.Close()

	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI: config.OpenAIConfig{
			APIKey:  "test",
			Model:   "fallback",
			BaseURL: server.URL,
			ExtraParams: map[string]any{
				"reasoning_effort": "medium",
				"temperature":      0.2,
			},
		},
	}
	registry := NewRegistry(base, []config.AgentConfig{{
		Name:            "image-maker",
		Provider:        "openai",
		BaseURL:         server.URL,
		APIKey:          "test",
		Model:           "gpt-image-2",
		ImageGeneration: true,
	}}, server.Client(), nil)
	agent, ok := registry.Get("image-maker")
	if !ok {
		t.Fatal("expected image-maker agent")
	}
	if _, err := agent.Inference(context.Background(), "draw a lake", nil); err != nil {
		t.Fatalf("Inference() error = %v", err)
	}
	if _, ok := gotBody["reasoning_effort"]; ok {
		t.Fatalf("did not expect inherited reasoning_effort on image request: %#v", gotBody)
	}
	if _, ok := gotBody["temperature"]; ok {
		t.Fatalf("did not expect inherited temperature on image request: %#v", gotBody)
	}
	if prompt, _ := gotBody["prompt"].(string); prompt != "draw a lake" {
		t.Fatalf("expected prompt only, got %#v", gotBody["prompt"])
	}
	if size, _ := gotBody["size"].(string); size != "1024x1024" {
		t.Fatalf("expected default image size, got %#v", gotBody["size"])
	}
}

func TestRegistry_ActiveAgentsIsSortedAndDescribed(t *testing.T) {
	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "basekey", Model: "basemodel"}}
	list := []config.AgentConfig{
		{Name: "beta", Description: "second", Model: "m1"},
		{Name: "alpha", Description: "first", Model: "m2"},
		{Name: "gamma", Model: "m3"},
		{Name: "paused", Description: "hidden", Model: "m4", Paused: true},
	}
	r := NewRegistry(base, list, http.DefaultClient, nil)
	got := r.ActiveAgents()
	want := []agentcatalog.Agent{
		{Name: "alpha", Description: "first"},
		{Name: "beta", Description: "second"},
		{Name: "gamma", Description: "no description provided"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected catalog: got %#v want %#v", got, want)
	}
}

func TestSetWorkdirRebuildsAgentSystemPrompt(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "basekey", Model: "basemodel"}}
	r := NewRegistry(base, []config.AgentConfig{{Name: "alpha", Description: "first", Model: "m", System: "mysys"}}, http.DefaultClient, nil)
	r.SetWorkdir(filepath.Join("tmp", "workspace"))

	a, ok := r.Get("alpha")
	if !ok {
		t.Fatalf("expected alpha present")
	}
	if !strings.Contains(a.System, "tmp/workspace") {
		t.Fatalf("expected rebuilt system prompt to include workdir, got %q", a.System)
	}
	if !strings.Contains(a.System, "mysys") {
		t.Fatalf("expected rebuilt system prompt to preserve agent system, got %q", a.System)
	}
	if strings.Contains(a.System, "alpha: first") {
		t.Fatalf("did not expect rebuilt system prompt to include agent metadata, got %q", a.System)
	}
	if !strings.Contains(a.System, "working directory is locked to") {
		t.Fatalf("expected rebuilt prompt to include default workdir guidance, got %q", a.System)
	}
}

func TestLocalAgentIgnoresResponsesAPIOverride(t *testing.T) {
	t.Parallel()

	var paths []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"chat-ok","tool_calls":[]}}]}`))
		case "/responses":
			resp := map[string]any{
				"output": []map[string]any{{"type": "message", "content": []map[string]any{{"type": "output_text", "text": "responses-ok"}}}},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI: config.OpenAIConfig{
			APIKey:  "test",
			Model:   "m",
			BaseURL: srv.URL,
			API:     "responses",
		},
	}
	list := []config.AgentConfig{{
		Name:     "local-s",
		Provider: "local",
		API:      "responses",
	}}

	r := NewRegistry(base, list, srv.Client(), nil)
	a, ok := r.Get("local-s")
	if !ok {
		t.Fatalf("expected local agent present")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := a.Inference(ctx, "hello", nil)
	if err != nil {
		t.Fatalf("unexpected inference error: %v", err)
	}
	if out != "chat-ok" {
		t.Fatalf("expected chat completion output, got %q", out)
	}
	if len(paths) == 0 || paths[0] != "/chat/completions" {
		t.Fatalf("expected first request to /chat/completions, got %#v", paths)
	}
	for _, p := range paths {
		if p == "/responses" {
			t.Fatalf("unexpected call to /responses for local agent: %#v", paths)
		}
	}
}

type agentAuthResolver struct {
	calls []string
	token string
}

func (r *agentAuthResolver) HTTPClient(provider string, base *http.Client) (*http.Client, error) {
	r.calls = append(r.calls, provider)
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = agentRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		clone := req.Clone(req.Context())
		clone.Header.Set("Authorization", "Bearer "+r.token)
		clone.Header.Del("x-api-key")
		return transport.RoundTrip(clone)
	})
	return &client, nil
}

type agentRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f agentRoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRegistryOpenAIAccountUsesOAuthResolverInsteadOfAgentAPIKey(t *testing.T) {
	var authorization string
	var apiKeyHeader string
	client := &http.Client{Transport: agentRoundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.String(), config.CodexBackendBaseURL+"/") {
			t.Fatalf("unexpected endpoint %s", r.URL.Host)
		}
		w := httptest.NewRecorder()
		authorization = r.Header.Get("Authorization")
		apiKeyHeader = r.Header.Get("x-api-key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","output":[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"oauth-ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
		return w.Result(), nil
	})}

	base := config.LLMClientConfig{
		Provider: "openrouter",
		OpenAI: config.OpenAIConfig{
			APIKey:  "sk-or-v1-base-key",
			BaseURL: "https://openrouter.ai/api/v1",
			Model:   "base-model",
		},
	}
	registry := NewRegistry(base, []config.AgentConfig{{
		Name:     "codex-agent",
		Provider: "openai-account",
		BaseURL:  config.CodexBackendBaseURL,
		APIKey:   "sk-or-v1-agent-key",
		Model:    "gpt-5.1-codex",
	}}, client, nil)
	if _, ok := registry.Get("codex-agent"); ok {
		t.Fatal("account agent should require an auth resolver")
	}

	resolver := &agentAuthResolver{token: "subscription-access-token"}
	registry.SetAuthResolver(resolver)
	agent, ok := registry.Get("codex-agent")
	if !ok {
		t.Fatal("expected account agent after configuring auth resolver")
	}
	output, err := agent.Inference(context.Background(), "hello", nil)
	if err != nil {
		t.Fatalf("Inference() error = %v", err)
	}
	if output != "oauth-ok" {
		t.Fatalf("Inference() = %q, want oauth-ok", output)
	}
	if authorization != "Bearer subscription-access-token" {
		t.Fatalf("Authorization = %q, want subscription OAuth token", authorization)
	}
	if apiKeyHeader != "" {
		t.Fatalf("x-api-key = %q, want empty", apiKeyHeader)
	}
	if len(resolver.calls) != 1 || resolver.calls[0] != "openai-account" {
		t.Fatalf("resolver calls = %v, want [openai-account]", resolver.calls)
	}
}
