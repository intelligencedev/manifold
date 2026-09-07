package agentd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
	"manifold/internal/skills"
)

func TestSkillStateRunConfigTranslation(t *testing.T) {
	t.Parallel()

	got := skillStateRunConfig(config.SkillStateConfig{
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

func TestSkillStateOverrideConfig(t *testing.T) {
	t.Parallel()

	base := config.SkillStateConfig{Enabled: true, MaxSteps: 50}
	require.Equal(t, base, skillStateOverrideConfig(base, nil))

	override := config.SkillStateConfig{Enabled: false, MaxSteps: 10}
	require.Equal(t, override, skillStateOverrideConfig(base, &override))
}

func stateSkill(t *testing.T) skills.Metadata {
	t.Helper()
	return skills.Metadata{
		SkillID: "project:warehouse",
		Name:    "warehouse",
		Execution: &skills.ExecutionSpec{
			Mode:              skills.ExecutionModeState,
			MaxSteps:          200,
			MaxRetriesPerStep: 6,
			Schema:            skillstate.Schema{"inventory": {Types: []string{skillstate.TypeObject}}},
			InitialState:      map[string]any{"inventory": map[string]any{}},
		},
	}
}

func TestSkillStateSpecForBuildsSpecAndPrefersSkillBounds(t *testing.T) {
	t.Parallel()

	spec, run, ok := skillStateSpecFor(stateSkill(t), "Track the shelves.", config.SkillStateConfig{
		Enabled:           true,
		MaxSteps:          25,
		MaxRetriesPerStep: 2,
	})
	require.True(t, ok)

	require.Equal(t, "project:warehouse", spec.SkillID)
	require.Equal(t, "Track the shelves.", spec.Instructions)
	require.Contains(t, spec.Schema, "inventory")
	require.Equal(t, map[string]any{"inventory": map[string]any{}}, spec.InitialState)

	require.Equal(t, 200, run.MaxSteps, "the skill's declared horizon wins over the config default")
	require.Equal(t, 6, run.MaxRetriesPerStep)
	require.False(t, run.Strict)
}

func TestSkillStateSpecForFallsBackToConfigBounds(t *testing.T) {
	t.Parallel()

	md := stateSkill(t)
	md.Execution.MaxSteps = 0
	md.Execution.MaxRetriesPerStep = 0

	_, run, ok := skillStateSpecFor(md, "instructions", config.SkillStateConfig{
		Enabled:           true,
		MaxSteps:          25,
		MaxRetriesPerStep: 2,
	})
	require.True(t, ok)
	require.Equal(t, 25, run.MaxSteps)
	require.Equal(t, 2, run.MaxRetriesPerStep)
}

func TestSkillStateSpecForStrictIsOneWay(t *testing.T) {
	t.Parallel()

	md := stateSkill(t)
	md.Execution.Strict = true

	_, run, ok := skillStateSpecFor(md, "instructions", config.SkillStateConfig{Enabled: true})
	require.True(t, ok)
	require.True(t, run.Strict, "a skill may tighten validation even when config does not")
}

func TestSkillStateSpecForDeclinesWhenNotApplicable(t *testing.T) {
	t.Parallel()

	enabled := config.SkillStateConfig{Enabled: true}

	t.Run("feature disabled", func(t *testing.T) {
		t.Parallel()
		_, _, ok := skillStateSpecFor(stateSkill(t), "instructions", config.SkillStateConfig{Enabled: false})
		require.False(t, ok, "config must be able to switch the mode off globally")
	})

	t.Run("skill has no execution block", func(t *testing.T) {
		t.Parallel()
		_, _, ok := skillStateSpecFor(skills.Metadata{SkillID: "project:plain"}, "instructions", enabled)
		require.False(t, ok)
	})

	t.Run("skill declares default mode", func(t *testing.T) {
		t.Parallel()
		md := stateSkill(t)
		md.Execution.Mode = skills.ExecutionModeDefault
		_, _, ok := skillStateSpecFor(md, "instructions", enabled)
		require.False(t, ok)
	})
}
