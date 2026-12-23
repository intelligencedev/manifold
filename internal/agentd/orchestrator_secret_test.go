package agentd

import (
	"context"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/agents"
	"manifold/internal/config"
	"manifold/internal/llm"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/testhelpers"
	"manifold/internal/tools"
)

func newOrchestratorSecretTestApp(t *testing.T, secretName, secretValue string) *app {
	t.Helper()

	baseTools := tools.NewRegistry()
	baseProvider := &testhelpers.FakeProvider{Resp: llm.Message{Role: "assistant", Content: "ok"}}
	specStore := databases.NewMemoryAgentsStore()
	if err := specStore.Init(context.Background()); err != nil {
		t.Fatalf("init agents store: %v", err)
	}
	return &app{
		cfg: &config.Config{
			Workdir:      ".",
			EnableTools:  true,
			SystemPrompt: "base system",
			LLMClient: config.LLMClientConfig{
				Provider: "openai",
				OpenAI:   config.OpenAIConfig{Model: "gpt-4.1", BaseURL: "https://api.openai.com/v1", APIKey: "sk-legacy-openai"},
			},
		},
		baseToolRegistry:  baseTools,
		llm:               baseProvider,
		specStore:         specStore,
		teamStore:         databases.NewMemoryAgentTeamsStore(),
		namedSecretsStore: newTestSecretsStore(t, secretName, secretValue),
		specRegistry:      agents.NewRegistry(config.LLMClientConfig{Provider: "openai"}, nil, nil, baseTools),
		engine: &agent.Engine{
			LLM:   baseProvider,
			Tools: baseTools,
			Model: "gpt-4.1",
		},
	}
}

// Changing the orchestrator's provider and picking a named secret must keep the
// selection: the save used to drop APIKeySecret, so the dropdown reset to
// "None" on the next read.
func TestApplyOrchestratorUpdateKeepsSelectedAPIKeySecret(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	a := newOrchestratorSecretTestApp(t, "OPENROUTER_KEY", "sk-openrouter-value")

	err := a.applyOrchestratorUpdate(ctx, persist.Agent{
		Name:           agents.OrchestratorName,
		Provider:       "openrouter",
		Model:          "moonshotai/kimi-k2",
		APIKeySecret:   "OPENROUTER_KEY",
		EnableTools:    true,
		DesktopControl: true,
	})
	if err != nil {
		t.Fatalf("applyOrchestratorUpdate: %v", err)
	}

	stored, ok, err := a.specStore.GetByName(ctx, systemUserID, agents.OrchestratorName)
	if err != nil || !ok {
		t.Fatalf("read stored orchestrator: ok=%v err=%v", ok, err)
	}
	if stored.APIKeySecret != "OPENROUTER_KEY" {
		t.Fatalf("expected the secret reference to persist, got %q", stored.APIKeySecret)
	}

	shown := a.orchestratorAgent(ctx, systemUserID)
	if !shown.DesktopControl {
		t.Fatal("expected the editor to keep control of other apps")
	}
	if shown.APIKeySecret != "OPENROUTER_KEY" {
		t.Fatalf("expected the editor to show the saved secret, got %q", shown.APIKeySecret)
	}

	// The live client must use the resolved credential, not the previous
	// provider's inline key.
	if got := a.cfg.LLMClient.OpenAI.APIKey; got != "sk-openrouter-value" {
		t.Fatalf("expected the resolved secret on the live config, got %q", got)
	}
}

// The resolved plaintext must never be copied into the inline api_key column;
// the named secret stays the single source of truth.
func TestApplyOrchestratorUpdateDoesNotPersistResolvedSecret(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	a := newOrchestratorSecretTestApp(t, "OPENROUTER_KEY", "sk-openrouter-value")

	if err := a.applyOrchestratorUpdate(ctx, persist.Agent{
		Name:         agents.OrchestratorName,
		Provider:     "openrouter",
		APIKeySecret: "OPENROUTER_KEY",
	}); err != nil {
		t.Fatalf("applyOrchestratorUpdate: %v", err)
	}

	stored, ok, err := a.specStore.GetByName(ctx, systemUserID, agents.OrchestratorName)
	if err != nil || !ok {
		t.Fatalf("read stored orchestrator: ok=%v err=%v", ok, err)
	}
	if stored.APIKey == "sk-openrouter-value" {
		t.Fatal("resolved secret value was written to the inline api key")
	}
}
