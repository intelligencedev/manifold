package agentd

import (
	"fmt"
	"net/http"
	"strings"

	"manifold/internal/agents"
	"manifold/internal/config"
	llmpkg "manifold/internal/llm"
	llmproviders "manifold/internal/llm/providers"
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
	// Agent is the assigned agent name when one was used.
	Agent string
}

func resolveEvolvingMemoryLLM(cfg *config.Config, mainLLM llmpkg.Provider, summaryLLM llmpkg.Provider, summaryModel string, httpClient *http.Client, specs *agents.Registry) (memoryJobLLM, error) {
	if cfg == nil {
		return memoryJobLLM{}, nil
	}
	job, err := resolveMemoryAgentJob(cfg.Memory.Agents.Evolving, cfg.Memory.Instructions.Evolving, specs)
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
			Agent:        job.Agent,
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
			Agent:        job.Agent,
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
		Agent:        job.Agent,
	}, nil
}

func resolveBeliefMemoryLLM(cfg *config.Config, mainLLM llmpkg.Provider, httpClient *http.Client, specs *agents.Registry) (memoryJobLLM, error) {
	if cfg == nil {
		return memoryJobLLM{}, nil
	}
	job, err := resolveMemoryAgentJob(cfg.Memory.Agents.BeliefDistillation, cfg.Memory.Instructions.BeliefDistillation, specs)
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
			Agent:        job.Agent,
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
		Agent:        job.Agent,
	}, nil
}

func resolveMagmaMemoryLLM(cfg *config.Config, mainLLM llmpkg.Provider, httpClient *http.Client, specs *agents.Registry) (memoryJobLLM, error) {
	if cfg == nil {
		return memoryJobLLM{}, nil
	}
	job, err := resolveMemoryAgentJob(cfg.Memory.Agents.MagmaConsolidation, cfg.Memory.Instructions.MagmaConsolidation, specs)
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
			Agent:        job.Agent,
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
		Agent:        job.Agent,
	}, nil
}

// resolveMemoryAgentJob looks up an assigned agent and computes the
// effective system prompt. Memory instruction overrides always win over the
// agent's configured system text. When no dedicated agent is
// assigned, Provider is nil and only SystemPrompt may be set from the override.
//
// The orchestrator is the default assignment and is handled as a sentinel: it
// has no registry entry, so it resolves to the primary llm_client and keeps the
// job's built-in system prompt. Inheriting the orchestrator's agent prompt would
// replace the task-specific memory instructions with a full agent runtime prompt.
func resolveMemoryAgentJob(agentName, instructionOverride string, specs *agents.Registry) (memoryJobLLM, error) {
	name := strings.TrimSpace(agentName)
	override := strings.TrimSpace(instructionOverride)

	out := memoryJobLLM{SystemPrompt: override, Agent: name}
	if config.DedicatedMemoryAgent(name) == "" {
		if name == "" {
			out.Agent = config.DefaultMemoryAgent
		}
		return out, nil
	}
	if specs == nil {
		return out, nil
	}
	agent, ok := specs.Get(name)
	if !ok || agent == nil {
		return memoryJobLLM{}, fmt.Errorf("memory agent %q not found", name)
	}
	provider := agent.Provider()
	if provider == nil {
		return memoryJobLLM{}, fmt.Errorf("memory agent %q has no provider", name)
	}
	out.Provider = provider
	out.Model = strings.TrimSpace(agent.Model)
	out.ProviderName = "agent:" + name
	// Memory-configured instructions override agent system instructions.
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
