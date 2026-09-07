package agentd

import (
	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
	"manifold/internal/skills"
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

// skillStateOverrideConfig layers a specialist override over the global config.
func skillStateOverrideConfig(base config.SkillStateConfig, override *config.SkillStateConfig) config.SkillStateConfig {
	if override == nil {
		return base
	}
	return *override
}

// skillStateSpecFor builds the runtime specification for a state-mode skill.
// The skill's markdown body is the procedural specification: it is read fresh
// per run so an edited SKILL.md takes effect without restarting.
//
// Per-skill bounds win over the configured defaults, since the skill author
// knows its horizon; the config still caps whether state mode runs at all.
func skillStateSpecFor(md skills.Metadata, instructions string, cfg config.SkillStateConfig) (skillstate.Spec, skillstate.RunConfig, bool) {
	if !md.Execution.IsState() || !cfg.Enabled {
		return skillstate.Spec{}, skillstate.RunConfig{}, false
	}
	spec := skillstate.Spec{
		SkillID:      md.SkillID,
		Name:         md.Name,
		Instructions: instructions,
		Schema:       md.Execution.Schema,
		InitialState: md.Execution.InitialState,
	}
	run := skillStateRunConfig(cfg)
	if md.Execution.MaxSteps > 0 {
		run.MaxSteps = md.Execution.MaxSteps
	}
	if md.Execution.MaxRetriesPerStep > 0 {
		run.MaxRetriesPerStep = md.Execution.MaxRetriesPerStep
	}
	if md.Execution.Strict {
		run.Strict = true
	}
	return spec, run, true
}
