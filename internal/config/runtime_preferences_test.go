package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyRuntime(t *testing.T) {
	t.Parallel()
	cfg := Config{Models: ModelsConfig{DefaultContextWindowTokens: 4096}}
	p := RuntimePreferences{Models: &ModelsConfig{DefaultContextWindowTokens: 8192}}
	for _, test := range []RuntimePreferences{
		{Models: &ModelsConfig{DefaultContextWindowTokens: -2}},
		{Models: &ModelsConfig{ContextWindows: map[string]int{"": 10}}},
		{SkillState: &SkillStateConfig{MaxSteps: -2}},
		{Harness: &HarnessConfig{Mode: "not-supported"}},
		{Harness: &HarnessConfig{MaxToolErrors: -1}},
		{Harness: &HarnessConfig{Compact: HarnessCompactConfig{PhaseThresholds: []float64{0.9, 0.5}}}},
		{Archaeology: &ArchaeologyConfig{Retrieval: ArchaeologyRetrievalConfig{TimeoutMs: -1}}},
		{Archaeology: &ArchaeologyConfig{AutoActivate: ArchaeologyAutoActivateConfig{MinConfidence: 1.1}}},
	} {
		if test.Models == nil {
			test.Models = p.Models
		}
		require.Error(t, cfg.ApplyRuntime(test))
		require.Equal(t, 4096, cfg.Models.DefaultContextWindowTokens)
	}
	p.Harness = &HarnessConfig{Enabled: true, Mode: "workflow"}
	p.SkillState = &SkillStateConfig{Enabled: true, MaxSteps: 11}
	p.Archaeology = &ArchaeologyConfig{Enabled: true}
	require.NoError(t, cfg.ApplyRuntime(p))
	require.Equal(t, 8192, cfg.Models.DefaultContextWindowTokens)
	require.Equal(t, 11, cfg.SkillState.MaxSteps)
	require.Positive(t, cfg.Harness.MaxRetriesPerStep)
	require.Zero(t, p.Harness.MaxRetriesPerStep)
	require.False(t, cfg.Archaeology.DecisionDistiller)
}
