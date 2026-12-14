package providers

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"
)

func TestProviderHeadersAreBoundToSelection(t *testing.T) {
	var calls, redirects atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			calls.Add(1)
			if r.Header.Get("X-Organization") != "selected" {
				t.Error("missing selected provider header")
			}
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		case "/elsewhere":
			redirects.Add(1)
		case "/other":
			if r.Header.Get("X-Organization") != "" {
				t.Error("provider header escaped onto shared client")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base := server.Client()
	headers := map[string]string{"X-Organization": "selected"}
	cfg := config.LLMClientConfig{Provider: "local", OpenAI: config.OpenAIConfig{
		BaseURL: server.URL + "/v1", Model: "test", ExtraHeaders: headers,
	}}
	client, err := BuildFromLLMClientConfig(cfg, base)
	if err != nil {
		t.Fatal(err)
	}
	headers["X-Organization"] = "replaced"
	if _, err = client.Chat(t.Context(), []llm.Message{{Role: "user", Content: "fixture"}}, nil, "test"); err == nil {
		t.Error("accepted provider redirect")
	}
	if calls.Load() != 1 || redirects.Load() != 0 {
		t.Errorf("calls=%d redirects=%d", calls.Load(), redirects.Load())
	}
	res, err := base.Get(server.URL + "/other")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}

func TestAccountsRequireTheirOwnEndpoint(t *testing.T) {
	for _, provider := range []string{"openai-account", "anthropic-account"} {
		cfg := config.LLMClientConfig{Provider: provider}
		cfg.Anthropic.BaseURL = "https://other.invalid"
		cfg.OpenAI.BaseURL = "https://other.invalid"
		resolver := &testAuthResolver{}
		if _, err := BuildWithAuth(cfg, nil, resolver); err == nil || len(resolver.calls) > 0 {
			t.Errorf("%s accepted an unrelated endpoint", provider)
		}
	}
}

func TestMissingLocalEndpointNeverUsesHostedDefault(t *testing.T) {
	if _, err := BuildFromLLMClientConfig(config.LLMClientConfig{Provider: "local"}, nil); err == nil {
		t.Fatal("local provider accepted empty endpoint")
	}
}
