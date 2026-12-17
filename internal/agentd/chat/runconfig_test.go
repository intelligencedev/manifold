package chat

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/harness"
	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
)

func TestSkillStateRunConfigTranslation(t *testing.T) {
	t.Parallel()

	got := SkillStateRunConfig(config.SkillStateConfig{
		Enabled:             true,
		MaxSteps:            120,
		MaxRetriesPerStep:   4,
		MaxStateBytes:       4096,
		MaxPatchBytes:       1024,
		MaxObservationBytes: 2048,
		Strict:              true,
	})

	require.Equal(t, skillstate.RunConfig{
		Enabled:             true,
		MaxSteps:            120,
		MaxRetriesPerStep:   4,
		MaxStateBytes:       4096,
		MaxPatchBytes:       1024,
		MaxObservationBytes: 2048,
		Strict:              true,
	}, got)
}

func TestHarnessOverrideConfigFillsDefaultsAndCopies(t *testing.T) {
	t.Parallel()
	base := config.HarnessConfig{Enabled: true, Mode: "base"}
	require.Equal(t, base, HarnessOverrideConfig(base, nil))

	override := &config.HarnessConfig{
		Enabled:           true,
		RequiredSteps:     []string{"plan"},
		ToolPrerequisites: map[string][]config.HarnessPrerequisite{"write": {{Tool: "read"}}},
	}
	got := HarnessOverrideConfig(base, override)
	require.Equal(t, "guarded_chat", got.Mode)
	require.Equal(t, 3, got.MaxRetriesPerStep)
	require.Equal(t, 2, got.MaxToolErrors)
	require.Equal(t, []string{"agent_response"}, got.TerminalTools)
	require.Equal(t, 4, got.Compact.KeepRecentSteps)
	require.Equal(t, []float64{0.60, 0.75, 0.90}, got.Compact.PhaseThresholds)
	got.RequiredSteps[0] = "changed"
	got.ToolPrerequisites["write"][0].Tool = "changed"
	require.Equal(t, "plan", override.RequiredSteps[0])
	require.Equal(t, "read", override.ToolPrerequisites["write"][0].Tool)

	run := HarnessRunConfig(*override)
	require.Equal(t, []harness.Prerequisite{{Tool: "read"}}, run.Workflow.ToolPrerequisites["write"])
	require.Nil(t, HarnessRunConfig(config.HarnessConfig{}).Workflow.ToolPrerequisites)
}

func TestSummaryCallTimeout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cfg  *config.Config
		want time.Duration
	}{
		{"nil", nil, 0},
		{"unset", &config.Config{}, 0},
		{"negative", &config.Config{Summary: config.SummaryConfig{CallTimeoutSeconds: -1}}, 0},
		{"set", &config.Config{Summary: config.SummaryConfig{CallTimeoutSeconds: 90}}, 90 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, SummaryCallTimeout(tc.cfg))
		})
	}
}
