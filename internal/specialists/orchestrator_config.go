package specialists

import (
	"maps"
	"net"
	"net/url"
	"strings"

	"manifold/internal/config"
	"manifold/internal/persistence"
)

// DefaultOrchestratorPrompt is used when no persisted system prompt is available.
const DefaultOrchestratorPrompt = "You are a helpful assistant with access to tools and specialists to help you complete objectives."

// scopedBase preserves model-only inheritance but never lends credentials
// to another provider or endpoint, including another path on the same host.
func scopedBase(base config.LLMClientConfig, provider, endpoint string, ownCredential bool) config.LLMClientConfig {
	changed := config.NormalizeProvider(base.Provider) != config.NormalizeProvider(provider)
	target := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	moved := target != "" && target != strings.TrimRight(base.ActiveBaseURL(), "/")
	base.Provider = provider
	if changed {
		if pd, ok := config.ProviderDefaults(provider); ok {
			// A local profile may already point at a loopback server.
			// Never fall through to a hosted SDK default for an empty local URL.
			u, err := url.Parse(base.ActiveBaseURL())
			if pd.Value != "local" || err != nil || !(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()) {
				base.SetActiveBaseURL(pd.BaseURL)
			}
			if pd.Backend == "openai" {
				base.OpenAI.API = pd.API
			}
		}
	}
	if changed || moved || ownCredential || isAccountProvider(provider) {
		base.SetActiveAPIKey("")
		base.OpenAI.ExtraHeaders = nil
	}
	return base
}

// ApplyLLMClientOverride overlays persisted specialist fields onto an LLM client config.
// It returns the updated config and resolved provider name.
func ApplyLLMClientOverride(base config.LLMClientConfig, sp persistence.Specialist) (config.LLMClientConfig, string) {
	provider := strings.TrimSpace(sp.Provider)
	if provider == "" {
		provider = base.Provider
	}
	cfg := scopedBase(base, provider, sp.BaseURL, strings.TrimSpace(sp.APIKeySecret) != "" || strings.TrimSpace(sp.APIKey) != "")

	switch config.ProviderBackend(provider) {
	case "anthropic":
		if isAccountProvider(provider) {
			if defaults, ok := config.ProviderDefaults(provider); ok {
				cfg.Anthropic.BaseURL = defaults.BaseURL
				cfg.Anthropic.ExtraParams = defaults.ExtraParams
			}
			cfg.Anthropic.APIKey = ""
		}
		if strings.TrimSpace(sp.BaseURL) != "" {
			cfg.Anthropic.BaseURL = strings.TrimSpace(sp.BaseURL)
		}
		if !isAccountProvider(provider) && strings.TrimSpace(sp.APIKey) != "" {
			cfg.Anthropic.APIKey = strings.TrimSpace(sp.APIKey)
		}
		if strings.TrimSpace(sp.Model) != "" {
			cfg.Anthropic.Model = strings.TrimSpace(sp.Model)
		}
		if len(sp.ExtraParams) > 0 {
			cfg.Anthropic.ExtraParams = mergeAnyMap(cfg.Anthropic.ExtraParams, sp.ExtraParams)
		}
	case "google":
		if strings.TrimSpace(sp.BaseURL) != "" {
			cfg.Google.BaseURL = strings.TrimSpace(sp.BaseURL)
		}
		if strings.TrimSpace(sp.APIKey) != "" {
			cfg.Google.APIKey = strings.TrimSpace(sp.APIKey)
		}
		if strings.TrimSpace(sp.Model) != "" {
			cfg.Google.Model = strings.TrimSpace(sp.Model)
		}
		if len(sp.ExtraParams) > 0 {
			cfg.Google.ExtraParams = mergeAnyMap(cfg.Google.ExtraParams, sp.ExtraParams)
		}
	default:
		if isAccountProvider(provider) {
			if defaults, ok := config.ProviderDefaults(provider); ok {
				cfg.OpenAI.API = defaults.API
				cfg.OpenAI.BaseURL = defaults.BaseURL
				cfg.OpenAI.ExtraParams = defaults.ExtraParams
			}
			cfg.OpenAI.APIKey = ""
		}
		if strings.TrimSpace(sp.BaseURL) != "" {
			cfg.OpenAI.BaseURL = strings.TrimSpace(sp.BaseURL)
		}
		if !isAccountProvider(provider) && strings.TrimSpace(sp.APIKey) != "" {
			cfg.OpenAI.APIKey = strings.TrimSpace(sp.APIKey)
		}
		if strings.TrimSpace(sp.Model) != "" {
			cfg.OpenAI.Model = strings.TrimSpace(sp.Model)
		}
		if sp.ExtraHeaders != nil {
			cfg.OpenAI.ExtraHeaders = sp.ExtraHeaders
		}
		if len(sp.ExtraParams) > 0 {
			cfg.OpenAI.ExtraParams = mergeAnyMap(cfg.OpenAI.ExtraParams, sp.ExtraParams)
		}
	}

	return cfg, provider
}

func isAccountProvider(provider string) bool {
	switch config.NormalizeProvider(provider) {
	case "openai-account", "anthropic-account":
		return true
	default:
		return false
	}
}

// ApplyOrchestratorConfig overlays a persisted orchestrator specialist on the runtime config.
// It returns the resolved provider name.
func ApplyOrchestratorConfig(cfg *config.Config, sp persistence.Specialist) string {
	llmCfg, provider := ApplyLLMClientOverride(cfg.LLMClient, sp)
	cfg.LLMClient = llmCfg
	cfg.EnableTools = sp.EnableTools
	if sp.RequestInfoEnabled != nil {
		cfg.RequestInfoEnabled = sp.RequestInfoEnabled
	}
	cfg.ToolAllowList = append([]string(nil), sp.AllowTools...)
	if sp.AutoDiscover != nil {
		cfg.AutoDiscover = *sp.AutoDiscover
	}
	cfg.SystemPrompt = sp.System
	if sp.Harness != nil {
		cfg.Harness = *harnessConfigFromStore(sp.Harness)
	}

	return provider
}

func mergeAnyMap(base, override map[string]any) map[string]any {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	if len(override) == 0 {
		out := make(map[string]any, len(base))
		maps.Copy(out, base)
		return out
	}
	out := make(map[string]any, len(base)+len(override))
	maps.Copy(out, base)
	maps.Copy(out, override)
	return out
}

func copyAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	maps.Copy(out, in)
	return out
}
