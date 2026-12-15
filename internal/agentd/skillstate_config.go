package agentd

import (
	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
)

// skillStateRunConfig translates the configured bounds into the runtime config.
func skillStateRunConfig(cfg config.SkillStateConfig) skillstate.RunConfig {
	return skillstate.RunConfig{
		Enabled:             cfg.Enabled,
		MaxSteps:            cfg.MaxSteps,
		MaxRetriesPerStep:   cfg.MaxRetriesPerStep,
		MaxStateBytes:       cfg.MaxStateBytes,
		MaxPatchBytes:       cfg.MaxPatchBytes,
		MaxObservationBytes: cfg.MaxObservationBytes,
		Strict:              cfg.Strict,
	}
}
