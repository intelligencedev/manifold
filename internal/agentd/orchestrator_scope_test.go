package agentd

import (
	"manifold/internal/persistence"
	"manifold/internal/specialists"
	"testing"
)

func TestOrchestratorNeverCopiesPrimaryCredential(t *testing.T) {
	a := newOrchestratorSecretTestApp(t, "KEY", "fixture")
	a.cfg.LLMClient.OpenAI.ExtraHeaders = map[string]string{"Authorization": "primary"}
	if err := a.applyOrchestratorUpdate(t.Context(), persistence.Specialist{Model: "new"}); err != nil {
		t.Fatal(err)
	}
	saved, ok, err := a.specStore.GetByName(t.Context(), systemUserID, specialists.OrchestratorName)
	if err != nil || !ok || saved.APIKey != "" || len(saved.ExtraHeaders) > 0 {
		t.Error("copied primary credentials to specialist")
	}
	if err := a.applyOrchestratorUpdate(t.Context(), persistence.Specialist{Provider: "openai-account", BaseURL: "https://other.invalid"}); err == nil {
		t.Fatal("accepted invalid account")
	}
	if a.cfg.LLMClient.Provider != "openai" {
		t.Error("failed save changed live config")
	}
}
func TestMissingSpecialistKeyNeverFallsBack(t *testing.T) {
	a := newOrchestratorSecretTestApp(t, "KEY", "fixture")
	s := persistence.Specialist{APIKeySecret: "absent", APIKey: "stale"}
	if a.resolveSpecialistAPIKey(t.Context(), systemUserID, s).APIKey != "" {
		t.Error("reused stale inline credential")
	}
}
