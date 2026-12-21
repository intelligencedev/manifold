package agentd

import (
	"manifold/internal/agents"
	"manifold/internal/persistence"
	"testing"
)

func TestOrchestratorNeverCopiesPrimaryCredential(t *testing.T) {
	a := newOrchestratorSecretTestApp(t, "KEY", "fixture")
	a.cfg.LLMClient.OpenAI.ExtraHeaders = map[string]string{"Authorization": "primary"}
	if err := a.applyOrchestratorUpdate(t.Context(), persistence.Agent{Model: "new"}); err != nil {
		t.Fatal(err)
	}
	saved, ok, err := a.specStore.GetByName(t.Context(), systemUserID, agents.OrchestratorName)
	if err != nil || !ok || saved.APIKey != "" || len(saved.ExtraHeaders) > 0 {
		t.Error("copied primary credentials to agent")
	}
	if err := a.applyOrchestratorUpdate(t.Context(), persistence.Agent{Provider: "openai-account", BaseURL: "https://other.invalid"}); err == nil {
		t.Fatal("accepted invalid account")
	}
	if a.cfg.LLMClient.Provider != "openai" {
		t.Error("failed save changed live config")
	}
}
func TestMissingAgentKeyNeverFallsBack(t *testing.T) {
	a := newOrchestratorSecretTestApp(t, "KEY", "fixture")
	s := persistence.Agent{APIKeySecret: "absent", APIKey: "stale"}
	if a.resolveAgentAPIKey(t.Context(), systemUserID, s).APIKey != "" {
		t.Error("reused stale inline credential")
	}
}
