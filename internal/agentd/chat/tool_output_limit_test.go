package chat

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/specialists"
)

func TestBuildSpecialistUsesConfiguredToolOutputTokenLimit(t *testing.T) {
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
			reg := specialists.NewRegistry(base, []config.SpecialistConfig{{Name: "coder"}}, http.DefaultClient, nil)
			d := Deps{
				Cfg: &config.Config{ToolOutputTokenLimit: tt.limit},
				SpecialistsRegistryForUser: func(context.Context, int64) (*specialists.Registry, error) {
					return reg, nil
				},
			}

			build := d.BuildSpecialist(context.Background(), BuildRequest{Name: "coder"})
			require.NoError(t, build.Err)
			require.NotNil(t, build.Engine)
			assert.Equal(t, tt.limit, build.Engine.ToolOutputTokenLimit)
		})
	}
}
