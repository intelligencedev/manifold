package config

import (
	_ "embed"
	"encoding/json"
	"strings"
)

// ProviderDefault describes the built-in defaults for an LLM provider: which
// client backs it, the default API surface and base URL, and the request
// ExtraParams pre-populated for onboarding and new specialists.
type ProviderDefault struct {
	Value string
	Label string
	Auth  string
	Model string
	// Backend selects the client and config sub-block that serve the provider:
	// "openai" (OpenAI-compatible), "anthropic" (Anthropic Messages API), or
	// "google". Providers sharing a Backend share that sub-config.
	Backend string
	// API is the OpenAI-compatible surface: "responses", "completions", or ""
	// (unused by non-openai backends).
	API string
	// BaseURL is the default endpoint; "" means the user must supply one.
	BaseURL string
	// ExtraParams are the default request params for the provider.
	ExtraParams map[string]any
}

// The desktop UI imports this same catalog at build time.
//
//go:embed providers.json
var providerCatalog []byte

var providers = loadProviders()

func loadProviders() []ProviderDefault {
	var defaults []ProviderDefault
	if err := json.Unmarshal(providerCatalog, &defaults); err != nil {
		panic(err)
	}
	return defaults
}

// KnownProviders returns the supported provider identifiers in display order.
func KnownProviders() []string {
	names := make([]string, len(providers))
	for i, p := range providers {
		names[i] = p.Value
	}
	return names
}

// providerDefaults holds the canonical defaults. Callers receive deep copies via
// ProviderDefaults so the canonical ExtraParams cannot be mutated.
var providerDefaults = map[string]ProviderDefault{
	"openai": {
		ExtraParams: map[string]any{
			"prompt_cache_key": "manifold-orchestrator",
			"reasoning_effort": "medium",
			"summary":          "auto",
		},
	},
	"openai-account": {
		ExtraParams: map[string]any{
			"prompt_cache_key": "manifold-orchestrator",
			"reasoning_effort": "medium",
		},
	},
	"anthropic": {
		ExtraParams: map[string]any{
			"cache_control": map[string]any{"type": "ephemeral"},
			"max_tokens":    16384,
			"thinking":      map[string]any{"type": "adaptive"},
		},
	},
	"anthropic-account": {
		ExtraParams: map[string]any{
			"cache_control": map[string]any{"type": "ephemeral"},
			"max_tokens":    16384,
			"thinking":      map[string]any{"type": "adaptive"},
		},
	},
	"google": {
		ExtraParams: map[string]any{
			"generation_config": map[string]any{
				"thinking_level":     "medium",
				"thinking_summaries": "auto",
			},
		},
	},
	"openrouter": {
		// OpenRouter exposes an OpenAI-compatible Responses API at /api/v1/responses.
		ExtraParams: map[string]any{
			"parallel_tool_calls": true,
			"reasoning":           map[string]any{"effort": "medium"},
		},
	},
	"llamacpp": {
		ExtraParams: map[string]any{
			"cache_prompt": true,
		},
	},
	"local": {
		ExtraParams: map[string]any{},
	},
}

// NormalizeProvider lower-cases and trims a provider identifier.
func NormalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

// ProviderDefaults returns a deep copy of the built-in defaults for a provider
// identifier (case-insensitive, whitespace-trimmed). ok is false when unknown.
func ProviderDefaults(provider string) (ProviderDefault, bool) {
	id := NormalizeProvider(provider)
	for _, pd := range providers {
		if pd.Value == id {
			pd.ExtraParams = deepCopyAnyMap(providerDefaults[id].ExtraParams)
			return pd, true
		}
	}
	return ProviderDefault{}, false
}

// DefaultProviderExtraParams returns a deep copy of a provider's default request
// params (empty, non-nil map when the provider is unknown or has none).
func DefaultProviderExtraParams(provider string) map[string]any {
	pd, ok := ProviderDefaults(provider)
	if !ok || pd.ExtraParams == nil {
		return map[string]any{}
	}
	return pd.ExtraParams
}

// deepCopyAnyMap returns a recursive copy of a map[string]any so nested default
// maps are not shared with callers.
func deepCopyAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if nested, ok := v.(map[string]any); ok {
			out[k] = deepCopyAnyMap(nested)
			continue
		}
		out[k] = v
	}
	return out
}
