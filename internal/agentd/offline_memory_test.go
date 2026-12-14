//go:build !memorypilot

package agentd

import (
	"manifold/internal/config"
	"manifold/internal/llm"
)

// Ambient pilot settings cannot turn ordinary unit tests into live calls.
func pilotOrchestrator() llm.Provider        { return nil }
func pilotDecisions() config.DecisionsConfig { return config.DecisionsConfig{} }
