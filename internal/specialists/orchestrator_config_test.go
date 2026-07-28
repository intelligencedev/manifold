package specialists

import (
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence"

	"github.com/stretchr/testify/require"
)

func TestApplyOrchestratorConfig_OpenAI(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		LLMClient: config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "orig", ExtraParams: map[string]any{"default": 0.1}}},
	}
	sp := persistence.Specialist{
		BaseURL:      "https://example.com",
		APIKey:       "key",
		Model:        "model",
		EnableTools:  true,
		AutoDiscover: boolPtr(true),
		AllowTools:   []string{"a", "b"},
		System:       "system",
		ExtraHeaders: map[string]string{"x": "y"},
		ExtraParams:  map[string]any{"temp": 0.2},
	}

	provider := ApplyOrchestratorConfig(cfg, sp)

	require.Equal(t, "openai", provider)
	require.Equal(t, "key", cfg.LLMClient.OpenAI.APIKey)
	require.Equal(t, "model", cfg.LLMClient.OpenAI.Model)
	require.Equal(t, "https://example.com", cfg.LLMClient.OpenAI.BaseURL)
	require.Equal(t, "system", cfg.SystemPrompt)
	require.True(t, cfg.EnableTools)
	require.True(t, cfg.AutoDiscover)
	require.Equal(t, []string{"a", "b"}, cfg.ToolAllowList)
	require.Equal(t, map[string]any{"default": 0.1, "temp": 0.2}, cfg.LLMClient.OpenAI.ExtraParams)
}

func TestApplyLLMClientOverride_OpenAI(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI:   config.OpenAIConfig{APIKey: "orig", ExtraParams: map[string]any{"base": 1}},
	}
	sp := persistence.Specialist{
		BaseURL:      "https://example.com",
		APIKey:       "key",
		Model:        "model",
		ExtraHeaders: map[string]string{"x": "y"},
		ExtraParams:  map[string]any{"temp": 0.7},
	}

	got, provider := ApplyLLMClientOverride(base, sp)

	require.Equal(t, "openai", provider)
	require.Equal(t, "https://example.com", got.OpenAI.BaseURL)
	require.Equal(t, "key", got.OpenAI.APIKey)
	require.Equal(t, "model", got.OpenAI.Model)
	require.Equal(t, map[string]string{"x": "y"}, got.OpenAI.ExtraHeaders)
	require.Equal(t, map[string]any{"base": 1, "temp": 0.7}, got.OpenAI.ExtraParams)
}

func TestApplyOrchestratorConfig_Anthropic(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		LLMClient: config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "orig"}},
	}
	sp := persistence.Specialist{
		Provider: "anthropic",
		BaseURL:  "https://anthropic.example",
		APIKey:   "anthro-key",
		Model:    "claude",
		ExtraParams: map[string]any{
			"temperature": 0.2,
		},
	}

	provider := ApplyOrchestratorConfig(cfg, sp)

	require.Equal(t, "anthropic", provider)
	require.Equal(t, "https://anthropic.example", cfg.LLMClient.Anthropic.BaseURL)
	require.Equal(t, "anthro-key", cfg.LLMClient.Anthropic.APIKey)
	require.Equal(t, "claude", cfg.LLMClient.Anthropic.Model)
	require.Equal(t, "orig", cfg.LLMClient.OpenAI.APIKey)
	require.Equal(t, map[string]any{"temperature": 0.2}, cfg.LLMClient.Anthropic.ExtraParams)
}

func TestApplyLLMClientOverride_AnthropicExtraParams(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider:  "anthropic",
		Anthropic: config.AnthropicConfig{ExtraParams: map[string]any{"base": 1}},
	}
	sp := persistence.Specialist{
		Provider:    "anthropic",
		ExtraParams: map[string]any{"temperature": 0.4},
	}

	got, provider := ApplyLLMClientOverride(base, sp)

	require.Equal(t, "anthropic", provider)
	require.Equal(t, map[string]any{"base": 1, "temperature": 0.4}, got.Anthropic.ExtraParams)
}

func TestApplyLLMClientOverride_GoogleExtraParams(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider: "google",
		Google:   config.GoogleConfig{ExtraParams: map[string]any{"base": true}},
	}
	sp := persistence.Specialist{
		Provider:    "google",
		ExtraParams: map[string]any{"topP": 0.8},
	}

	got, provider := ApplyLLMClientOverride(base, sp)

	require.Equal(t, "google", provider)
	require.Equal(t, map[string]any{"base": true, "topP": 0.8}, got.Google.ExtraParams)
}

func TestApplyLLMClientOverride_OpenAIAccountClearsInheritedAPIKey(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider: "openrouter",
		OpenAI: config.OpenAIConfig{
			APIKey:      "sk-or-v1-base-key",
			BaseURL:     "https://openrouter.ai/api/v1",
			API:         "responses",
			ExtraParams: map[string]any{"reasoning": map[string]any{"effort": "medium"}},
		},
	}
	sp := persistence.Specialist{
		Provider: "openai-account",
		APIKey:   "sk-or-v1-persisted-specialist-key",
		Model:    "gpt-5.1-codex",
	}

	got, provider := ApplyLLMClientOverride(base, sp)

	require.Equal(t, "openai-account", provider)
	require.Empty(t, got.OpenAI.APIKey)
	require.Equal(t, config.CodexBackendBaseURL, got.OpenAI.BaseURL)
	require.Equal(t, "responses", got.OpenAI.API)
	require.Equal(t, "gpt-5.1-codex", got.OpenAI.Model)
	require.Equal(t, "medium", got.OpenAI.ExtraParams["reasoning_effort"])
	require.NotContains(t, got.OpenAI.ExtraParams, "reasoning")
}

func TestApplyLLMClientOverride_AnthropicAccountUsesAdaptiveThinking(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider: "anthropic",
		Anthropic: config.AnthropicConfig{
			APIKey:      "anthropic-api-key",
			BaseURL:     "https://stale.example",
			ExtraParams: map[string]any{"thinking": map[string]any{"type": "ephemeral"}},
		},
	}
	sp := persistence.Specialist{
		Provider: "anthropic-account",
		APIKey:   "persisted-api-key",
		Model:    "claude-opus-4-1",
	}

	got, provider := ApplyLLMClientOverride(base, sp)

	require.Equal(t, "anthropic-account", provider)
	require.Empty(t, got.Anthropic.APIKey)
	require.Equal(t, "https://api.anthropic.com", got.Anthropic.BaseURL)
	require.Equal(t, "claude-opus-4-1", got.Anthropic.Model)
	require.Equal(t, map[string]any{"type": "adaptive"}, got.Anthropic.ExtraParams["thinking"])
}

func boolPtr(value bool) *bool {
	v := value
	return &v
}
