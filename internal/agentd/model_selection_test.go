package agentd

import (
	"manifold/internal/persistence"
	"manifold/internal/specialists"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVerifiedModelSurvivesOldOrchestrator(t *testing.T) {
	a := newOrchestratorSecretTestApp(t, "KEY", "key")
	d, _ := profileFixture(t)
	a.desktopSettings = d
	a.singleUser = true
	require.NoError(t, d.commit(0, testPrimary("new-key", "chosen")))
	require.NoError(t, d.restore(a.cfg))
	old := persistence.Specialist{Name: specialists.OrchestratorName, Provider: "openai", Model: "obsolete", BaseURL: "https://old.invalid", APIKey: "stale", System: "my prompt", EnableTools: true}
	_, err := a.specStore.Upsert(t.Context(), systemUserID, old)
	require.NoError(t, err)
	a.engine.Model = "chosen"
	a.bindSpecialistsToEngine(t.Context())
	require.Equal(t, "chosen", a.engine.Model)
	require.Equal(t, "my prompt", a.cfg.SystemPrompt)
	require.Equal(t, "chosen", a.orchestratorSpecialist(t.Context(), systemUserID).Model)
	require.NoError(t, a.seedOnboardingPrompt(t.Context(), systemUserID))
	previous, _, err := a.specStore.GetByName(t.Context(), systemUserID, specialists.OrchestratorName)
	require.NoError(t, err)
	require.Equal(t, "my prompt", previous.System)
	require.Equal(t, "obsolete", previous.Model, "startup must leave legacy data untouched")
}
func TestPromptSeedingNeverCopiesPrimaryKey(t *testing.T) {
	a := newOrchestratorSecretTestApp(t, "KEY", "fixture")
	require.NoError(t, a.seedOnboardingPrompt(t.Context(), systemUserID))
	sp, ok, err := a.specStore.GetByName(t.Context(), systemUserID, specialists.OrchestratorName)
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, sp.APIKey)
	require.Empty(t, sp.ExtraHeaders)
}
