package agentd

import (
	"fmt"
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
