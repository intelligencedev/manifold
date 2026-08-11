package agentd

import (
	"fmt"
	"maps"
	"net/http"
	"strings"

	"manifold/internal/config"
	llmpkg "manifold/internal/llm"
	llmproviders "manifold/internal/llm/providers"
	"manifold/internal/specialists"
)

func resolveLLMClientModel(cfg config.LLMClientConfig) string {
	// Resolve against the sub-config that backs the provider (openrouter is
	// Anthropic-backed, so its model lives in the Anthropic sub-config).
	pd, _ := config.ProviderDefaults(cfg.Provider)
	switch pd.Backend {
	case "anthropic":
		return strings.TrimSpace(cfg.Anthropic.Model)
	case "google":
		return strings.TrimSpace(cfg.Google.Model)
	default:
		return strings.TrimSpace(cfg.OpenAI.Model)
	}
}

func mergeStringMap(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	maps.Copy(out, base)
	maps.Copy(out, override)
	return out
}

func mergeAnyMap(base, override map[string]any) map[string]any {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]any, len(base)+len(override))
	maps.Copy(out, base)
	maps.Copy(out, override)
	return out
}

func hasLLMClientOverride(cfg config.LLMClientConfig) bool {
	if strings.TrimSpace(cfg.Provider) != "" {
		return true
	}
	if strings.TrimSpace(cfg.OpenAI.APIKey) != "" || strings.TrimSpace(cfg.OpenAI.Model) != "" || strings.TrimSpace(cfg.OpenAI.BaseURL) != "" || strings.TrimSpace(cfg.OpenAI.SummaryModel) != "" || strings.TrimSpace(cfg.OpenAI.SummaryBaseURL) != "" || strings.TrimSpace(cfg.OpenAI.API) != "" || len(cfg.OpenAI.ExtraHeaders) > 0 || len(cfg.OpenAI.ExtraParams) > 0 || cfg.OpenAI.LogPayloads {
		return true
	}
	if strings.TrimSpace(cfg.Anthropic.APIKey) != "" || strings.TrimSpace(cfg.Anthropic.Model) != "" || strings.TrimSpace(cfg.Anthropic.BaseURL) != "" || cfg.Anthropic.MaxTokens != 0 || len(cfg.Anthropic.ExtraParams) > 0 || cfg.Anthropic.PromptCache.Enabled || cfg.Anthropic.PromptCache.CacheSystem || cfg.Anthropic.PromptCache.CacheTools || cfg.Anthropic.PromptCache.CacheMessages {
		return true
	}
	if strings.TrimSpace(cfg.Google.APIKey) != "" || strings.TrimSpace(cfg.Google.Model) != "" || strings.TrimSpace(cfg.Google.BaseURL) != "" || cfg.Google.Timeout != 0 || googleContextCacheConfigured(cfg.Google.ContextCache) || len(cfg.Google.ExtraParams) > 0 {
		return true
	}
	return false
}

func googleContextCacheConfigured(cfg config.GoogleContextCacheConfig) bool {
	return cfg.Enabled ||
		cfg.AutoCreate ||
		cfg.TTLSeconds != 0 ||
		cfg.CacheSystem ||
		cfg.CacheTools ||
		strings.TrimSpace(cfg.CachedContent) != "" ||
		strings.TrimSpace(cfg.DisplayName) != ""
}

func mergeLLMClientConfig(base, override config.LLMClientConfig) config.LLMClientConfig {
	out := base
	if provider := strings.TrimSpace(override.Provider); provider != "" {
		out.Provider = strings.ToLower(provider)
	}
	if value := strings.TrimSpace(override.OpenAI.APIKey); value != "" {
		out.OpenAI.APIKey = value
	}
	if value := strings.TrimSpace(override.OpenAI.Model); value != "" {
		out.OpenAI.Model = value
	}
	if value := strings.TrimSpace(override.OpenAI.BaseURL); value != "" {
		out.OpenAI.BaseURL = value
	}
	if value := strings.TrimSpace(override.OpenAI.SummaryModel); value != "" {
		out.OpenAI.SummaryModel = value
	}
	if value := strings.TrimSpace(override.OpenAI.SummaryBaseURL); value != "" {
		out.OpenAI.SummaryBaseURL = value
	}
	if value := strings.TrimSpace(override.OpenAI.API); value != "" {
		out.OpenAI.API = value
	}
	if len(override.OpenAI.ExtraHeaders) > 0 {
		out.OpenAI.ExtraHeaders = mergeStringMap(out.OpenAI.ExtraHeaders, override.OpenAI.ExtraHeaders)
	}
	if len(override.OpenAI.ExtraParams) > 0 {
		out.OpenAI.ExtraParams = mergeAnyMap(out.OpenAI.ExtraParams, override.OpenAI.ExtraParams)
	}
	if override.OpenAI.LogPayloads {
		out.OpenAI.LogPayloads = true
	}

	if value := strings.TrimSpace(override.Anthropic.APIKey); value != "" {
		out.Anthropic.APIKey = value
	}
	if value := strings.TrimSpace(override.Anthropic.Model); value != "" {
		out.Anthropic.Model = value
	}
	if value := strings.TrimSpace(override.Anthropic.BaseURL); value != "" {
		out.Anthropic.BaseURL = value
	}
	if override.Anthropic.MaxTokens != 0 {
		out.Anthropic.MaxTokens = override.Anthropic.MaxTokens
	}
	if len(override.Anthropic.ExtraParams) > 0 {
		out.Anthropic.ExtraParams = mergeAnyMap(out.Anthropic.ExtraParams, override.Anthropic.ExtraParams)
	}
	if override.Anthropic.PromptCache.Enabled {
		out.Anthropic.PromptCache.Enabled = true
	}
	if override.Anthropic.PromptCache.CacheSystem {
		out.Anthropic.PromptCache.CacheSystem = true
	}
	if override.Anthropic.PromptCache.CacheTools {
		out.Anthropic.PromptCache.CacheTools = true
	}
	if override.Anthropic.PromptCache.CacheMessages {
		out.Anthropic.PromptCache.CacheMessages = true
	}

	if value := strings.TrimSpace(override.Google.APIKey); value != "" {
		out.Google.APIKey = value
	}
	if value := strings.TrimSpace(override.Google.Model); value != "" {
		out.Google.Model = value
	}
	if value := strings.TrimSpace(override.Google.BaseURL); value != "" {
		out.Google.BaseURL = value
	}
	if override.Google.Timeout != 0 {
		out.Google.Timeout = override.Google.Timeout
	}
	if googleContextCacheConfigured(override.Google.ContextCache) {
		out.Google.ContextCache = override.Google.ContextCache
	}
	if len(override.Google.ExtraParams) > 0 {
		out.Google.ExtraParams = mergeAnyMap(out.Google.ExtraParams, override.Google.ExtraParams)
	}

	return out
}

func llmClientHasExplicitModel(cfg config.LLMClientConfig, providerName string) bool {
	switch config.ProviderBackend(providerName) {
	case "anthropic":
		return strings.TrimSpace(cfg.Anthropic.Model) != ""
	case "google":
		return strings.TrimSpace(cfg.Google.Model) != ""
	default:
		return strings.TrimSpace(cfg.OpenAI.Model) != ""
	}
}

// memoryJobLLM is the resolved provider + model + system prompt for a memory job.
type memoryJobLLM struct {
	Provider     llmpkg.Provider
	Model        string
	ProviderName string
	// SystemPrompt is the effective system instruction for the job.
	// Empty means the caller should use its built-in default.
	SystemPrompt string
	// Specialist is the assigned specialist name when one was used.
	Specialist string
}

func resolveEvolvingMemoryLLM(cfg *config.Config, mainLLM llmpkg.Provider, summaryLLM llmpkg.Provider, summaryModel string, httpClient *http.Client, specs *specialists.Registry) (memoryJobLLM, error) {
	if cfg == nil {
		return memoryJobLLM{}, nil
	}
	job, err := resolveMemorySpecialistJob(cfg.Memory.Specialists.Evolving, cfg.Memory.Instructions.Evolving, specs)
	if err != nil {
		return memoryJobLLM{}, err
	}
	if job.Provider != nil {
		return job, nil
	}
	memModel := strings.TrimSpace(cfg.EvolvingMemory.Model)
	if summaryLLM != nil && strings.TrimSpace(summaryModel) != "" && memModel == "" {
		return memoryJobLLM{
			Provider:     summaryLLM,
			Model:        strings.TrimSpace(summaryModel),
			ProviderName: "summary",
			SystemPrompt: job.SystemPrompt,
			Specialist:   job.Specialist,
		}, nil
	}
	model := resolveLLMClientModel(cfg.LLMClient)
	if memModel != "" {
		model = memModel
	}
	if mainLLM != nil {
		return memoryJobLLM{
			Provider:     mainLLM,
			Model:        model,
			ProviderName: strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider)),
			SystemPrompt: job.SystemPrompt,
			Specialist:   job.Specialist,
		}, nil
	}
	provider, err := llmproviders.BuildFromLLMClientConfig(cfg.LLMClient, httpClient)
	if err != nil {
		return memoryJobLLM{}, err
	}
	return memoryJobLLM{
		Provider:     provider,
		Model:        model,
		ProviderName: strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider)),
		SystemPrompt: job.SystemPrompt,
		Specialist:   job.Specialist,
	}, nil
}

func resolveBeliefMemoryLLM(cfg *config.Config, mainLLM llmpkg.Provider, httpClient *http.Client, specs *specialists.Registry) (memoryJobLLM, error) {
	if cfg == nil {
		return memoryJobLLM{}, nil
	}
	job, err := resolveMemorySpecialistJob(cfg.Memory.Specialists.BeliefDistillation, cfg.Memory.Instructions.BeliefDistillation, specs)
	if err != nil {
		return memoryJobLLM{}, err
	}
	if job.Provider != nil {
		return job, nil
	}
	if mainLLM != nil {
		return memoryJobLLM{
			Provider:     mainLLM,
			Model:        resolveLLMClientModel(cfg.LLMClient),
			ProviderName: strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider)),
			SystemPrompt: job.SystemPrompt,
			Specialist:   job.Specialist,
		}, nil
	}
	provider, err := llmproviders.BuildFromLLMClientConfig(cfg.LLMClient, httpClient)
	if err != nil {
		return memoryJobLLM{}, err
	}
	return memoryJobLLM{
		Provider:     provider,
		Model:        resolveLLMClientModel(cfg.LLMClient),
		ProviderName: strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider)),
		SystemPrompt: job.SystemPrompt,
		Specialist:   job.Specialist,
	}, nil
}

func resolveMagmaMemoryLLM(cfg *config.Config, mainLLM llmpkg.Provider, httpClient *http.Client, specs *specialists.Registry) (memoryJobLLM, error) {
	if cfg == nil {
		return memoryJobLLM{}, nil
	}
	job, err := resolveMemorySpecialistJob(cfg.Memory.Specialists.MagmaConsolidation, cfg.Memory.Instructions.MagmaConsolidation, specs)
	if err != nil {
		return memoryJobLLM{}, err
	}
	if job.Provider != nil {
		return job, nil
	}
	model := strings.TrimSpace(cfg.Magma.Consolidation.Model)
	if mainLLM != nil {
		return memoryJobLLM{
			Provider:     mainLLM,
			Model:        model,
			ProviderName: strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider)),
			SystemPrompt: job.SystemPrompt,
			Specialist:   job.Specialist,
		}, nil
	}
	provider, err := llmproviders.BuildFromLLMClientConfig(cfg.LLMClient, httpClient)
	if err != nil {
		return memoryJobLLM{}, err
	}
	return memoryJobLLM{
		Provider:     provider,
		Model:        model,
		ProviderName: strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider)),
		SystemPrompt: job.SystemPrompt,
		Specialist:   job.Specialist,
	}, nil
}

// resolveMemorySpecialistJob looks up an assigned specialist and computes the
// effective system prompt. Memory instruction overrides always win over the
// specialist's configured system text. When no dedicated specialist is
// assigned, Provider is nil and only SystemPrompt may be set from the override.
//
// The orchestrator is the default assignment and is handled as a sentinel: it
// has no registry entry, so it resolves to the primary llm_client and keeps the
// job's built-in system prompt. Inheriting the orchestrator's agent prompt would
// replace the task-specific memory instructions with a full agent runtime prompt.
func resolveMemorySpecialistJob(specialistName, instructionOverride string, specs *specialists.Registry) (memoryJobLLM, error) {
	name := strings.TrimSpace(specialistName)
	override := strings.TrimSpace(instructionOverride)

	out := memoryJobLLM{SystemPrompt: override, Specialist: name}
	if config.DedicatedMemorySpecialist(name) == "" {
		if name == "" {
			out.Specialist = config.DefaultMemorySpecialist
		}
		return out, nil
	}
	if specs == nil {
		return out, nil
	}
	agent, ok := specs.Get(name)
	if !ok || agent == nil {
		return memoryJobLLM{}, fmt.Errorf("memory specialist %q not found", name)
	}
	provider := agent.Provider()
	if provider == nil {
		return memoryJobLLM{}, fmt.Errorf("memory specialist %q has no provider", name)
	}
	out.Provider = provider
	out.Model = strings.TrimSpace(agent.Model)
	out.ProviderName = "specialist:" + name
	// Memory-configured instructions override specialist system instructions.
	if out.SystemPrompt == "" {
		if sys, ok := specs.ConfiguredSystem(name); ok {
			out.SystemPrompt = strings.TrimSpace(sys)
		}
	}
	return out, nil
}

func buildSummaryLLM(cfg *config.Config, httpClient *http.Client) (llmpkg.Provider, string, error) {
	return buildSummaryLLMWithAuth(cfg, httpClient, nil)
}

func buildSummaryLLMWithAuth(cfg *config.Config, httpClient *http.Client, resolver llmproviders.AuthResolver) (llmpkg.Provider, string, error) {
	if !cfg.Summary.Enabled {
		return nil, "", nil
	}
	provider, err := llmproviders.BuildWithAuth(cfg.Summary.LLMClient, httpClient, resolver)
	if err != nil {
		return nil, "", err
	}
	return provider, resolveLLMClientModel(cfg.Summary.LLMClient), nil
}
