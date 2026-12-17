package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "gopkg.in/yaml.v3"

	"manifold/internal/config"
)

// The secret lands in the sub-config backing the summary provider, not the
// primary one, so summaries can use their own provider and credential.
func TestResolveSummaryAPIKey_LoadsSecretIntoActiveProvider(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		provider string
		key      func(config.LLMClientConfig) string
	}{
		{"openai", "openai", func(c config.LLMClientConfig) string { return c.OpenAI.APIKey }},
		{"anthropic", "anthropic", func(c config.LLMClientConfig) string { return c.Anthropic.APIKey }},
		{"google", "google", func(c config.LLMClientConfig) string { return c.Google.APIKey }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := newTestSecretsStore(t, "SUMMARY_KEY", "sk-summary")
			cfg := &config.Config{}
			cfg.Summary.LLMClient.Provider = tt.provider
			cfg.Summary.APIKeySecret = "SUMMARY_KEY"

			resolveSummaryAPIKey(context.Background(), store, cfg)

			if got := tt.key(cfg.Summary.LLMClient); got != "sk-summary" {
				t.Fatalf("expected %s key to be loaded, got %q", tt.provider, got)
			}
		})
	}
}

func TestResolveSummaryAPIKey_KeepsInheritedKeyWhenSecretMissing(t *testing.T) {
	t.Parallel()

	store := newTestSecretsStore(t, "OTHER", "value")
	cfg := &config.Config{}
	cfg.Summary.LLMClient.Provider = "openai"
	cfg.Summary.LLMClient.OpenAI.APIKey = "inherited"
	cfg.Summary.APIKeySecret = "NOT_DEFINED"

	resolveSummaryAPIKey(context.Background(), store, cfg)

	if cfg.Summary.LLMClient.OpenAI.APIKey != "inherited" {
		t.Fatalf("inherited key was clobbered by a missing secret: %q", cfg.Summary.LLMClient.OpenAI.APIKey)
	}
}

func TestApplySummarySettings_RoutesEndpointAndSecretToProvider(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	applySummarySettings(cfg, agentdSettings{
		SummaryProvider:     "anthropic",
		SummaryModel:        "claude-haiku-4-5",
		SummaryURL:          "https://api.anthropic.com",
		SummaryAPIKeySecret: " SUMMARY_KEY ",
	})

	if cfg.Summary.APIKeySecret != "SUMMARY_KEY" {
		t.Fatalf("expected trimmed secret reference, got %q", cfg.Summary.APIKeySecret)
	}
	if cfg.Summary.LLMClient.Anthropic.BaseURL != "https://api.anthropic.com" {
		t.Fatalf("expected anthropic base URL, got %q", cfg.Summary.LLMClient.Anthropic.BaseURL)
	}
	if cfg.Summary.LLMClient.OpenAI.BaseURL != "" {
		t.Fatalf("openai base URL should be untouched, got %q", cfg.Summary.LLMClient.OpenAI.BaseURL)
	}

	got := currentSummaryAgentdSettings(cfg)
	if got.SummaryAPIKeySecret != "SUMMARY_KEY" || got.SummaryURL != "https://api.anthropic.com" || got.SummaryModel != "claude-haiku-4-5" {
		t.Fatalf("settings did not round-trip: %+v", got)
	}

	// "None" clears the reference.
	applySummarySettings(cfg, agentdSettings{SummaryProvider: "anthropic"})
	if cfg.Summary.APIKeySecret != "" {
		t.Fatalf("expected the secret reference to be cleared, got %q", cfg.Summary.APIKeySecret)
	}
}

// Only the reference is persisted, and model/endpoint go under the summary
// provider's backend so they survive a restart.
func TestPersistToConfigYAML_WritesSummarySecretReferenceUnderProvider(t *testing.T) {
	tmpDir := filepath.Dir(profileConfig(t))
	if err := os.WriteFile(filepath.Join(tmpDir, "config.yaml"), []byte("summary:\n  enabled: true\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg := &config.Config{}
	settings := agentdSettings{
		SummaryProvider:     "anthropic",
		SummaryModel:        "claude-haiku-4-5",
		SummaryURL:          "https://api.anthropic.com",
		SummaryAPIKeySecret: "SUMMARY_KEY",
	}
	if err := applyAgentdSettings(cfg, settings); err != nil {
		t.Fatalf("applyAgentdSettings: %v", err)
	}
	cfg.Summary.LLMClient.SetActiveAPIKey("sk-resolved-plaintext")

	if err := persistToConfigYAML(cfg, settings); err != nil {
		t.Fatalf("persistToConfigYAML: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(tmpDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(contents), "sk-resolved-plaintext") {
		t.Fatalf("resolved secret leaked into config.yaml:\n%s", contents)
	}
	var root struct {
		Summary config.SummaryConfig `yaml:"summary"`
	}
	if err := yaml.Unmarshal(contents, &root); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if root.Summary.APIKeySecret != "SUMMARY_KEY" {
		t.Fatalf("expected apiKeySecret reference, got %q", root.Summary.APIKeySecret)
	}
	client := root.Summary.LLMClient
	if client.Anthropic.Model != "claude-haiku-4-5" || client.Anthropic.BaseURL != "https://api.anthropic.com" {
		t.Fatalf("expected model and endpoint under anthropic, got %+v", client.Anthropic)
	}
	if client.OpenAI.Model != "" || client.OpenAI.BaseURL != "" {
		t.Fatalf("expected nothing written under openai, got %+v", client.OpenAI)
	}
}
