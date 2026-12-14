package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyMemory(t *testing.T) {
	t.Parallel()
	cfg := Config{}
	applyDefaults(&cfg)
	p := MemoryPreferences{Memory: cfg.Memory, Transit: cfg.Transit}
	p.Memory.Enabled = true
	p.Memory.Instructions.MagmaConsolidation = "lesson"
	p.Memory.Evolving.ProjectReuse = true
	p.Transit.DefaultSearchLimit = 27
	require.NoError(t, cfg.ApplyMemory(p))
	require.True(t, cfg.MemoryConfigured)
	require.True(t, cfg.BeliefMemory.Enabled && cfg.Magma.Enabled && cfg.EvolvingMemory.Enabled)
	require.Equal(t, "lesson", cfg.Magma.Consolidation.Prompts.ConsolidationExtraction)
	require.Equal(t, cfg.Memory.Evolving, cfg.EvolvingMemory)
	require.True(t, cfg.EvolvingMemory.ProjectReuse)
	require.Equal(t, 27, cfg.Transit.DefaultSearchLimit)
	prior := cfg
	p.Memory.Enabled = false
	p.Memory.Evolving.MinRerankScore = 2
	require.Error(t, cfg.ApplyMemory(p))
	require.Equal(t, prior, cfg)
	p.Memory.Evolving.MinRerankScore = 0
	require.NoError(t, cfg.ApplyMemory(p))
	require.False(t, cfg.BeliefMemory.Enabled || cfg.Magma.Enabled || cfg.EvolvingMemory.Enabled)
}
