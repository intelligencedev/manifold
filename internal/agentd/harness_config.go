package agentd

import (
	"manifold/internal/config"
	persist "manifold/internal/persistence"
)

func harnessConfigFromPersist(in *persist.SpecialistHarness) *config.HarnessConfig {
	if in == nil {
		return nil
	}
	out := &config.HarnessConfig{
		Enabled:           in.Enabled,
		Mode:              in.Mode,
		RescueEnabled:     in.RescueEnabled,
		MaxRetriesPerStep: in.MaxRetriesPerStep,
		MaxToolErrors:     in.MaxToolErrors,
		TerminalTools:     append([]string(nil), in.TerminalTools...),
		RequiredSteps:     append([]string(nil), in.RequiredSteps...),
		ToolPrerequisites: make(map[string][]config.HarnessPrerequisite, len(in.ToolPrerequisites)),
		Compact: config.HarnessCompactConfig{
			Enabled:         in.Compact.Enabled,
			KeepRecentSteps: in.Compact.KeepRecentSteps,
			PhaseThresholds: append([]float64(nil), in.Compact.PhaseThresholds...),
		},
	}
	for tool, entries := range in.ToolPrerequisites {
		for _, entry := range entries {
			out.ToolPrerequisites[tool] = append(out.ToolPrerequisites[tool], config.HarnessPrerequisite{
				Tool:     entry.Tool,
				MatchArg: entry.MatchArg,
			})
		}
	}
	if len(out.ToolPrerequisites) == 0 {
		out.ToolPrerequisites = nil
	}
	return out
}
