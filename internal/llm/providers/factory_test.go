package providers

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	openaillm "manifold/internal/llm/openai"
)

type testAuthResolver struct{ calls []string }

func (r *testAuthResolver) HTTPClient(provider string, base *http.Client) (*http.Client, error) {
	r.calls = append(r.calls, provider)
	if base == nil {
		return http.DefaultClient, nil
	}
	return base, nil
}

func TestBuildLlamaCppUsesOpenAIClient(t *testing.T) {
	cfg := config.LLMClientConfig{Provider: "llamacpp"}
	cfg.OpenAI.Model = "test-model"

	p, err := BuildFromLLMClientConfig(cfg, nil)
	if err != nil {
		t.Fatalf("BuildFromLLMClientConfig(llamacpp) error: %v", err)
	}
	if _, ok := p.(*openaillm.Client); !ok {
		t.Fatalf("expected *openai.Client for llamacpp, got %T", p)
	}
}

func TestBuildOpenRouterUsesOpenAIResponsesClient(t *testing.T) {
	cfg := config.LLMClientConfig{Provider: "openrouter"}
	cfg.OpenAI.Model = "openai/gpt-5"
	cfg.OpenAI.BaseURL = "https://openrouter.ai/api/v1"

	p, err := BuildFromLLMClientConfig(cfg, nil)
	if err != nil {
		t.Fatalf("BuildFromLLMClientConfig(openrouter) error: %v", err)
	}
	if _, ok := p.(*openaillm.Client); !ok {
		t.Fatalf("expected *openai.Client for openrouter, got %T", p)
	}
}

func TestBuildUnknownProviderStillErrors(t *testing.T) {
	if _, err := BuildFromLLMClientConfig(config.LLMClientConfig{Provider: "nope"}, nil); err == nil {
		t.Fatalf("expected error for unknown provider")
	}
}

func TestBuildWithAuthRequiresResolverForAccountProvider(t *testing.T) {
	_, err := BuildWithAuth(config.LLMClientConfig{Provider: "openai-account"}, nil, nil)
	if err == nil {
		t.Fatal("expected account provider without resolver to fail")
	}
}

func TestBuildWithAuthUsesResolverForAccountProviders(t *testing.T) {
	resolver := &testAuthResolver{}
	for _, provider := range []string{"openai-account", "anthropic-account"} {
		t.Run(provider, func(t *testing.T) {
			providerInstance, err := BuildWithAuth(config.LLMClientConfig{Provider: provider}, nil, resolver)
			if err != nil {
				t.Fatalf("BuildWithAuth(%s) error: %v", provider, err)
			}
			if providerInstance == nil {
				t.Fatal("expected provider")
			}
		})
	}
	if got, want := resolver.calls, []string{"openai-account", "anthropic-account"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolver calls = %v, want %v", got, want)
	}
}

func TestBuildWithAuthEnablesCodexAccountProtocol(t *testing.T) {
	resolver := &testAuthResolver{}
	providerInstance, err := BuildWithAuth(config.LLMClientConfig{
		Provider: "openai-account",
		OpenAI: config.OpenAIConfig{
			Model: "gpt-5.6-luna",
		},
	}, nil, resolver)
	if err != nil {
		t.Fatalf("BuildWithAuth(openai-account) error: %v", err)
	}
	client, ok := providerInstance.(*openaillm.Client)
	if !ok {
		t.Fatalf("provider = %T, want *openai.Client", providerInstance)
	}
	if client.SupportsTokenization() {
		t.Fatal("Codex account client should not probe unsupported tokenization endpoints")
	}
}

func TestDisconnectedProviderSkipsAccountResolution(t *testing.T) {
	t.Parallel()
	resolver := &testAuthResolver{}
	p, err := BuildWithAuth(config.LLMClientConfig{Disconnected: true, Provider: "openai-account"}, nil, resolver)
	require.NoError(t, err)
	_, err = p.Chat(t.Context(), nil, nil, "")
	require.ErrorIs(t, err, errDisconnected)
	require.ErrorIs(t, p.ChatStream(t.Context(), nil, nil, "", nil), errDisconnected)
	require.Empty(t, resolver.calls)
}
