package chat

import (
	"time"

	"manifold/internal/agent/harness"
	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
)

// HarnessRunConfig translates configured harness settings into runtime settings.
func HarnessRunConfig(cfg config.HarnessConfig) harness.RunConfig {
	prereqs := make(map[string][]harness.Prerequisite, len(cfg.ToolPrerequisites))
	for tool, entries := range cfg.ToolPrerequisites {
		for _, entry := range entries {
			prereqs[tool] = append(prereqs[tool], harness.Prerequisite{
				Tool:     entry.Tool,
				MatchArg: entry.MatchArg,
			})
		}
	}
	if len(prereqs) == 0 {
		prereqs = nil
	}
	return harness.RunConfig{
		Mode:              harness.Mode(cfg.Mode),
		RescueEnabled:     cfg.RescueEnabled,
		MaxRetriesPerStep: cfg.MaxRetriesPerStep,
		MaxToolErrors:     cfg.MaxToolErrors,
		Workflow: harness.WorkflowConfig{
			RequiredSteps:     append([]string(nil), cfg.RequiredSteps...),
			TerminalTools:     append([]string(nil), cfg.TerminalTools...),
			ToolPrerequisites: prereqs,
		},
		Compact: harness.CompactConfig{
			Enabled:         cfg.Compact.Enabled,
			KeepRecentSteps: cfg.Compact.KeepRecentSteps,
			PhaseThresholds: append([]float64(nil), cfg.Compact.PhaseThresholds...),
		},
	}
}

// HarnessOverrideConfig copies a specialist override and fills its defaults.
// A nil override keeps the base settings.
func HarnessOverrideConfig(base config.HarnessConfig, override *config.HarnessConfig) config.HarnessConfig {
	if override == nil {
		return base
	}
	out := *override
	out.TerminalTools = append([]string(nil), override.TerminalTools...)
	out.RequiredSteps = append([]string(nil), override.RequiredSteps...)
	if len(override.ToolPrerequisites) > 0 {
		out.ToolPrerequisites = make(map[string][]config.HarnessPrerequisite, len(override.ToolPrerequisites))
		for tool, entries := range override.ToolPrerequisites {
			out.ToolPrerequisites[tool] = append([]config.HarnessPrerequisite(nil), entries...)
		}
	}
	out.Compact.PhaseThresholds = append([]float64(nil), override.Compact.PhaseThresholds...)
	applyHarnessOverrideDefaults(&out)
	return out
}

func applyHarnessOverrideDefaults(cfg *config.HarnessConfig) {
	if cfg.Mode == "" {
		cfg.Mode = "guarded_chat"
	}
	if cfg.MaxRetriesPerStep <= 0 {
		cfg.MaxRetriesPerStep = 3
	}
	if cfg.MaxToolErrors <= 0 {
		cfg.MaxToolErrors = 2
	}
	if len(cfg.TerminalTools) == 0 {
		cfg.TerminalTools = []string{"agent_response"}
	}
	if cfg.Compact.KeepRecentSteps <= 0 {
		cfg.Compact.KeepRecentSteps = 4
	}
	if len(cfg.Compact.PhaseThresholds) == 0 {
		cfg.Compact.PhaseThresholds = []float64{0.60, 0.75, 0.90}
	}
}

// SkillStateRunConfig translates the configured bounds into the runtime config.
func SkillStateRunConfig(cfg config.SkillStateConfig) skillstate.RunConfig {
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

// SummaryCallTimeout bounds one summarization call; zero means no limit.
func SummaryCallTimeout(cfg *config.Config) time.Duration {
	if cfg == nil || cfg.Summary.CallTimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(cfg.Summary.CallTimeoutSeconds) * time.Second
}
