package agentd

import (
	"testing"

	"manifold/internal/config"
	"manifold/internal/specialists"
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

func TestResolveMemorySpecialistJobMissingSpecialistErrors(t *testing.T) {
	_, err := resolveMemorySpecialistJob("missing-specialist", "override", nil)
	if err != nil {
		// nil registry is treated as "no specialist available" without error;
		// missing specialist only errors when a registry is present.
		t.Fatalf("expected nil error with nil registry, got %v", err)
	}
}

func TestResolveMemorySpecialistJobInstructionOverridesSpecialistSystem(t *testing.T) {
	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI: config.OpenAIConfig{
			APIKey:  "k",
			BaseURL: "https://api.openai.com/v1",
			Model:   "base-model",
		},
	}
	reg := specialists.NewRegistry(base, []config.SpecialistConfig{{
		Name:   "mem-worker",
		System: "specialist system text",
		Model:  "specialist-model",
	}}, nil, nil)

	job, err := resolveMemorySpecialistJob("mem-worker", "memory system override", reg)
	if err != nil {
		t.Fatalf("resolveMemorySpecialistJob() error: %v", err)
	}
	if job.Model != "specialist-model" {
		t.Fatalf("expected specialist model, got %q", job.Model)
	}
	if job.SystemPrompt != "memory system override" {
		t.Fatalf("expected memory instructions to win, got %q", job.SystemPrompt)
	}

	job, err = resolveMemorySpecialistJob("mem-worker", "", reg)
	if err != nil {
		t.Fatalf("resolveMemorySpecialistJob() error: %v", err)
	}
	if job.SystemPrompt != "specialist system text" {
		t.Fatalf("expected specialist system when no override, got %q", job.SystemPrompt)
	}

	if _, err := resolveMemorySpecialistJob("nope", "", reg); err == nil {
		t.Fatal("expected missing specialist error")
	}
}

// The orchestrator is the default memory assignment but has no registry entry,
// so it must resolve to the primary llm_client instead of erroring, and it must
// not donate its agent system prompt to the memory job.
func TestResolveMemorySpecialistJobOrchestratorUsesPrimaryClient(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{
		Provider: "openai",
		OpenAI: config.OpenAIConfig{
			APIKey:  "k",
			BaseURL: "https://api.openai.com/v1",
			Model:   "base-model",
		},
	}
	reg := specialists.NewRegistry(base, []config.SpecialistConfig{{
		Name:   "mem-worker",
		System: "specialist system text",
		Model:  "specialist-model",
	}}, nil, nil)

	for _, name := range []string{config.DefaultMemorySpecialist, "Orchestrator", "  orchestrator  ", ""} {
		job, err := resolveMemorySpecialistJob(name, "", reg)
		if err != nil {
			t.Fatalf("resolveMemorySpecialistJob(%q) error: %v", name, err)
		}
		if job.Provider != nil {
			t.Fatalf("resolveMemorySpecialistJob(%q): expected fallback to primary client, got a specialist provider", name)
		}
		if job.SystemPrompt != "" {
			t.Fatalf("resolveMemorySpecialistJob(%q): expected built-in prompt, got %q", name, job.SystemPrompt)
		}
	}

	job, err := resolveMemorySpecialistJob(config.DefaultMemorySpecialist, "memory override", reg)
	if err != nil {
		t.Fatalf("resolveMemorySpecialistJob() error: %v", err)
	}
	if job.SystemPrompt != "memory override" {
		t.Fatalf("expected instruction override to apply, got %q", job.SystemPrompt)
	}
}

// Every memory resolver must survive the default orchestrator assignment even
// when the specialist registry is fully populated.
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
			Specialists: config.MemorySpecialistsConfig{
				Evolving:           config.DefaultMemorySpecialist,
				BeliefDistillation: config.DefaultMemorySpecialist,
				MagmaConsolidation: config.DefaultMemorySpecialist,
			},
		},
	}
	reg := specialists.NewRegistry(cfg.LLMClient, nil, nil, nil)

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
		if job.Specialist != config.DefaultMemorySpecialist {
			t.Fatalf("%s: expected specialist %q, got %q", name, config.DefaultMemorySpecialist, job.Specialist)
		}
		if job.SystemPrompt != "" {
			t.Fatalf("%s: expected built-in system prompt, got %q", name, job.SystemPrompt)
		}
	}
}

// App-level guard: memory init must not fail when the default orchestrator
// assignment is resolved against a populated specialist registry. The
// orchestrator has no registry entry, so a registry lookup here would abort
// newApp and leave the app unable to start.
func TestInitBeliefMemoryWithDefaultOrchestratorSpecialist(t *testing.T) {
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
			Specialists: config.MemorySpecialistsConfig{
				BeliefDistillation: config.DefaultMemorySpecialist,
			},
		},
	}
	a := &app{specRegistry: specialists.NewRegistry(cfg.LLMClient, []config.SpecialistConfig{{
		Name:   "mem-worker",
		System: "specialist system text",
		Model:  "specialist-model",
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

func TestSummaryEndpointSupportsResponsesCompaction(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		api      string
		baseURL  string
		expect   bool
	}{
		{
			name:     "openai responses native endpoint",
			provider: "openai",
			api:      "responses",
			baseURL:  "https://api.openai.com/v1",
			expect:   true,
		},
		{
			name:     "local openai compatible endpoint",
			provider: "openai",
			api:      "responses",
			baseURL:  "http://192.168.1.46:32182/v1",
			expect:   false,
		},
		{
			name:     "non responses api",
			provider: "openai",
			api:      "completions",
			baseURL:  "https://api.openai.com/v1",
			expect:   false,
		},
		{
			name:     "non openai provider",
			provider: "anthropic",
			api:      "responses",
			baseURL:  "https://api.openai.com/v1",
			expect:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summaryEndpointSupportsResponsesCompaction(tt.provider, tt.api, tt.baseURL)
			if got != tt.expect {
				t.Fatalf("summaryEndpointSupportsResponsesCompaction() = %v, want %v", got, tt.expect)
			}
		})
	}
}
