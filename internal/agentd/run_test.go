package agentd

import (
	"testing"

	"manifold/internal/agents"
	"manifold/internal/config"
)

func TestResolveEvolvingMemoryLLMUsesModelOverrideAndInstructions(t *testing.T) {
	cfg := &config.Config{
		LLMClient: config.LLMClientConfig{
			Provider: "openai",
			OpenAI: config.OpenAIConfig{
				APIKey:  "base-key",
				BaseURL: "https://api.openai.com/v1",
				Model:   "base-model",
			},
		},
		EvolvingMemory: config.EvolvingMemoryConfig{
			Model: "memory-local-model",
		},
		Memory: config.MemoryConfig{
			Instructions: config.MemoryInstructionsConfig{
				Evolving: "custom evolving system",
			},
		},
	}

	job, err := resolveEvolvingMemoryLLM(cfg, nil, nil, "", nil, nil)
	if err != nil {
		t.Fatalf("resolveEvolvingMemoryLLM() error: %v", err)
	}
	if job.Provider == nil {
		t.Fatalf("expected provider to be constructed")
	}
	if job.ProviderName != "openai" {
		t.Fatalf("expected provider openai, got %q", job.ProviderName)
	}
	if job.Model != "memory-local-model" {
		t.Fatalf("expected memory-local-model, got %q", job.Model)
	}
	if job.SystemPrompt != "custom evolving system" {
		t.Fatalf("expected system prompt override, got %q", job.SystemPrompt)
	}
}

func TestResolveMemoryAgentJobMissingAgentErrors(t *testing.T) {
	_, err := resolveMemoryAgentJob("missing-agent", "override", nil)
	if err != nil {
		// nil registry is treated as "no agent available" without error;
		// missing agent only errors when a registry is present.
		t.Fatalf("expected nil error with nil registry, got %v", err)
	}
}

func TestResolveMemoryAgentJobInstructionOverridesAgentSystem(t *testing.T) {
	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI: config.OpenAIConfig{
			APIKey:  "k",
			BaseURL: "https://api.openai.com/v1",
			Model:   "base-model",
		},
	}
	reg := agents.NewRegistry(base, []config.AgentConfig{{
		Name:   "mem-worker",
		System: "agent system text",
		Model:  "agent-model",
	}}, nil, nil)

	job, err := resolveMemoryAgentJob("mem-worker", "memory system override", reg)
	if err != nil {
		t.Fatalf("resolveMemoryAgentJob() error: %v", err)
	}
	if job.Model != "agent-model" {
		t.Fatalf("expected agent model, got %q", job.Model)
	}
	if job.SystemPrompt != "memory system override" {
		t.Fatalf("expected memory instructions to win, got %q", job.SystemPrompt)
	}

	job, err = resolveMemoryAgentJob("mem-worker", "", reg)
	if err != nil {
		t.Fatalf("resolveMemoryAgentJob() error: %v", err)
	}
	if job.SystemPrompt != "agent system text" {
		t.Fatalf("expected agent system when no override, got %q", job.SystemPrompt)
	}

	if _, err := resolveMemoryAgentJob("nope", "", reg); err == nil {
		t.Fatal("expected missing agent error")
	}
}

// The orchestrator is the default memory assignment but has no registry entry,
// so it must resolve to the primary llm_client instead of erroring, and it must
// not donate its agent system prompt to the memory job.
func TestResolveMemoryAgentJobOrchestratorUsesPrimaryClient(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI: config.OpenAIConfig{
			APIKey:  "k",
			BaseURL: "https://api.openai.com/v1",
			Model:   "base-model",
		},
	}
	reg := agents.NewRegistry(base, []config.AgentConfig{{
		Name:   "mem-worker",
		System: "agent system text",
		Model:  "agent-model",
	}}, nil, nil)

	for _, name := range []string{config.DefaultMemoryAgent, "Orchestrator", "  orchestrator  ", ""} {
		job, err := resolveMemoryAgentJob(name, "", reg)
		if err != nil {
			t.Fatalf("resolveMemoryAgentJob(%q) error: %v", name, err)
		}
		if job.Provider != nil {
			t.Fatalf("resolveMemoryAgentJob(%q): expected fallback to primary client, got a agent provider", name)
		}
		if job.SystemPrompt != "" {
			t.Fatalf("resolveMemoryAgentJob(%q): expected built-in prompt, got %q", name, job.SystemPrompt)
		}
	}

	job, err := resolveMemoryAgentJob(config.DefaultMemoryAgent, "memory override", reg)
	if err != nil {
		t.Fatalf("resolveMemoryAgentJob() error: %v", err)
	}
	if job.SystemPrompt != "memory override" {
		t.Fatalf("expected instruction override to apply, got %q", job.SystemPrompt)
	}
}

// Every memory resolver must survive the default orchestrator assignment even
// when the agent registry is fully populated.
func TestResolveMemoryLLMDefaultsToOrchestratorClient(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		LLMClient: config.LLMClientConfig{
			Provider: "openai",
			OpenAI: config.OpenAIConfig{
				APIKey:  "base-key",
				BaseURL: "https://api.openai.com/v1",
				Model:   "base-model",
			},
		},
		Memory: config.MemoryConfig{
			Agents: config.MemoryAgentsConfig{
				Evolving:           config.DefaultMemoryAgent,
				BeliefDistillation: config.DefaultMemoryAgent,
				MagmaConsolidation: config.DefaultMemoryAgent,
			},
		},
	}
	reg := agents.NewRegistry(cfg.LLMClient, nil, nil, nil)

	evolving, err := resolveEvolvingMemoryLLM(cfg, nil, nil, "", nil, reg)
	if err != nil {
		t.Fatalf("resolveEvolvingMemoryLLM() error: %v", err)
	}
	belief, err := resolveBeliefMemoryLLM(cfg, nil, nil, reg)
	if err != nil {
		t.Fatalf("resolveBeliefMemoryLLM() error: %v", err)
	}
	magma, err := resolveMagmaMemoryLLM(cfg, nil, nil, reg)
	if err != nil {
		t.Fatalf("resolveMagmaMemoryLLM() error: %v", err)
	}

	for name, job := range map[string]memoryJobLLM{"evolving": evolving, "belief": belief, "magma": magma} {
		if job.Provider == nil {
			t.Fatalf("%s: expected provider built from primary llm_client", name)
		}
		if job.ProviderName != "openai" {
			t.Fatalf("%s: expected provider openai, got %q", name, job.ProviderName)
		}
		if job.Agent != config.DefaultMemoryAgent {
			t.Fatalf("%s: expected agent %q, got %q", name, config.DefaultMemoryAgent, job.Agent)
		}
		if job.SystemPrompt != "" {
			t.Fatalf("%s: expected built-in system prompt, got %q", name, job.SystemPrompt)
		}
	}
}

// App-level guard: memory init must not fail when the default orchestrator
// assignment is resolved against a populated agent registry. The
// orchestrator has no registry entry, so a registry lookup here would abort
// newApp and leave the app unable to start.
func TestInitBeliefMemoryWithDefaultOrchestratorAgent(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		LLMClient: config.LLMClientConfig{
			Provider: "openai",
			OpenAI: config.OpenAIConfig{
				APIKey:  "base-key",
				BaseURL: "https://api.openai.com/v1",
				Model:   "base-model",
			},
		},
		BeliefMemory: config.BeliefMemoryConfig{
			Enabled:            true,
			EnableDistillation: true,
			Distillation:       config.BeliefMemoryDistillationConfig{Mode: "llm"},
		},
		Memory: config.MemoryConfig{
			Agents: config.MemoryAgentsConfig{
				BeliefDistillation: config.DefaultMemoryAgent,
			},
		},
	}
	a := &app{specRegistry: agents.NewRegistry(cfg.LLMClient, []config.AgentConfig{{
		Name:   "mem-worker",
		System: "agent system text",
		Model:  "agent-model",
	}}, nil, nil)}

	if err := a.initBeliefMemory(cfg, nil, nil); err != nil {
		t.Fatalf("initBeliefMemory() error: %v", err)
	}
	if a.beliefLLM == nil {
		t.Fatal("expected belief LLM bound to the primary client")
	}
	if a.beliefModel != "base-model" {
		t.Fatalf("expected orchestrator model base-model, got %q", a.beliefModel)
	}
	if a.beliefSystemPrompt != "" {
		t.Fatalf("expected built-in distiller prompt, got %q", a.beliefSystemPrompt)
	}
}
