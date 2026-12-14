package chat

import (
	"context"
	"testing"

	"manifold/internal/agent"

	"github.com/stretchr/testify/require"
)

func TestBuildRequiresDependencies(t *testing.T) {
	t.Parallel()
	var deps Deps
	for _, build := range []func(context.Context, BuildRequest) BuildResult{
		deps.BuildOrchestrator, deps.BuildSpecialist, deps.BuildTeam,
	} {
		result := build(t.Context(), BuildRequest{})
		require.Error(t, result.Err)
		require.Nil(t, result.Engine)
		require.GreaterOrEqual(t, result.StatusCode, 500)
	}
}

func TestSanitizeImageGenerationBuild(t *testing.T) {
	engine := &agent.Engine{
		System:            "system",
		UserPromptContext: "context",
		MaxSteps:          10,
		SummaryEnabled:    true,
		HarnessEnabled:    true,
	}

	result := SanitizeImageGenerationBuild(BuildResult{Engine: engine, ImageGeneration: true})
	if result.Engine.MaxSteps != 1 || result.Engine.System != "" || !result.Engine.DisableMemory {
		t.Fatalf("image build was not sanitized: %+v", result.Engine)
	}
}
