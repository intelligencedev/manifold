package chat

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/agents"
	"manifold/internal/config"
)

func TestBuildAgentUsesConfiguredToolOutputTokenLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		limit int
	}{
		{name: "configured", limit: 50_000},
		{name: "disabled", limit: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "k", Model: "m"}}
			reg := agents.NewRegistry(base, []config.AgentConfig{{Name: "coder"}}, http.DefaultClient, nil)
			d := Deps{
				Cfg: &config.Config{ToolOutputTokenLimit: tt.limit},
				AgentsRegistryForUser: func(context.Context, int64) (*agents.Registry, error) {
					return reg, nil
				},
			}

			build := d.BuildAgent(context.Background(), BuildRequest{Name: "coder"})
			require.NoError(t, build.Err)
			require.NotNil(t, build.Engine)
			assert.Equal(t, tt.limit, build.Engine.ToolOutputTokenLimit)
		})
	}
}
