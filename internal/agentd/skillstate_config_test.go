package agentd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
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
