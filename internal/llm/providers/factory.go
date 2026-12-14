package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/llm/anthropic"
	"manifold/internal/llm/google"
	openaillm "manifold/internal/llm/openai"
)

// Build constructs an llm.Provider based on the configured provider name.
// - openai: uses the OpenAI client
// - local: uses the OpenAI client with completions API
// - anthropic/google: providers backed by vendor SDKs
func Build(cfg config.Config, httpClient *http.Client) (llm.Provider, error) {
	return BuildFromLLMClientConfig(cfg.LLMClient, httpClient)
}

// AuthResolver supplies an OAuth-decorating HTTP client for account providers.
type AuthResolver interface {
	HTTPClient(provider string, base *http.Client) (*http.Client, error)
}

// BuildFromLLMClientConfig constructs an llm.Provider from an LLM client config.
func BuildFromLLMClientConfig(cfg config.LLMClientConfig, httpClient *http.Client) (llm.Provider, error) {
	return BuildWithAuth(cfg, httpClient, nil)
}

// BuildWithAuth constructs an LLM provider, resolving account credentials when required.
func BuildWithAuth(cfg config.LLMClientConfig, httpClient *http.Client, resolver AuthResolver) (llm.Provider, error) {
	if cfg.Disconnected {
		return disconnected{}, nil
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if pd, ok := config.ProviderDefaults(provider); ok && pd.Auth == "oauth" {
		if endpoint := strings.TrimRight(cfg.ActiveBaseURL(), "/"); endpoint != "" && endpoint != pd.BaseURL {
			return nil, fmt.Errorf("account provider %q requires its built-in endpoint", provider)
		}
	}
	switch provider {
	case "", "openai":
		return openaillm.New(cfg.OpenAI, httpClient), nil
	case "local":
		if cfg.ActiveBaseURL() == "" {
			return nil, fmt.Errorf("local provider requires an explicit endpoint")
		}
		oc := cfg.OpenAI
		oc.API = "completions"
		return openaillm.New(oc, httpClient), nil
	case "llamacpp", "openrouter":
		// OpenAI-compatible variant: reuse the OpenAI client with the provider's
		// default API surface (per config.ProviderDefaults).
		oc := cfg.OpenAI
		if pd, ok := config.ProviderDefaults(cfg.Provider); ok && pd.API != "" {
			oc.API = pd.API
		}
		return openaillm.New(oc, httpClient), nil
	case "openai-account":
		client, err := resolveAuth(resolver, "openai-account", httpClient)
		if err != nil {
			return nil, err
		}
		oc := cfg.OpenAI
		oc.APIKey = ""
		oc.API = "responses"
		oc.CodexAccount = true
		oc.BaseURL = config.CodexBackendBaseURL
		return openaillm.New(oc, client), nil
	case "anthropic":
		return anthropic.New(cfg.Anthropic, httpClient), nil
	case "anthropic-account":
		client, err := resolveAuth(resolver, "anthropic-account", httpClient)
		if err != nil {
			return nil, err
		}
		ac := cfg.Anthropic
		ac.APIKey = ""
		ac.OAuthMode = true
		ac.BaseURL = "https://api.anthropic.com"
		return anthropic.New(ac, client), nil
	case "google":
		g, err := google.New(cfg.Google, httpClient)
		if err != nil {
			return nil, err
		}
		return g, nil
	default:
		return nil, fmt.Errorf("unsupported llm provider: %s", cfg.Provider)
	}
}

func resolveAuth(resolver AuthResolver, provider string, base *http.Client) (*http.Client, error) {
	if resolver == nil {
		return nil, fmt.Errorf("llm provider %q requires a signed-in account; this process has no credential store", provider)
	}
	return resolver.HTTPClient(provider, base)
}

type disconnected struct{}

var errDisconnected = errors.New("choose a provider in Settings under Models")

func (disconnected) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	return llm.Message{}, errDisconnected
}
func (disconnected) ChatStream(context.Context, []llm.Message, []llm.ToolSchema, string, llm.StreamHandler) error {
	return errDisconnected
}
