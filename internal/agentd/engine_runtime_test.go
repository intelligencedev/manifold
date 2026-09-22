package agentd

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/config"
	"manifold/internal/specialists"
	agenttools "manifold/internal/tools/agents"
)

func TestRefreshLexMinifyRuntimeUpdatesActiveEngine(t *testing.T) {
	t.Parallel()

	a := &app{
		cfg: &config.Config{
			LexMinify: config.LexMinifyConfig{
				Enabled:                true,
				Level:                  4,
				Zones:                  7,
				CurrentRequestMaxLevel: 2,
			},
		},
		engine: &agent.Engine{},
	}

	a.refreshLexMinifyRuntime()

	if got, want := a.engine.LexMinifyLevel, 4; got != want {
		t.Fatalf("engine lexminify level = %d, want %d", got, want)
	}
	if got, want := a.engine.LexMinifyZones, 7; got != want {
		t.Fatalf("engine lexminify zones = %d, want %d", got, want)
	}
	if got, want := a.engine.LexMinifyCurrentMax, 2; got != want {
		t.Fatalf("engine lexminify current max = %d, want %d", got, want)
	}
}

func TestRefreshToolOutputRuntimeUpdatesLiveComponents(t *testing.T) {
	t.Parallel()

	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "k", Model: "m"}}
	specReg := specialists.NewRegistry(base, []config.SpecialistConfig{{Name: "s1"}}, http.DefaultClient, nil)
	userReg := specialists.NewRegistry(base, []config.SpecialistConfig{{Name: "u1"}}, http.DefaultClient, nil)
	delegator := agenttools.NewDelegator(nil, specReg, nil, 5)
	a := &app{
		cfg:           &config.Config{ToolOutputTokenLimit: 40_000},
		engine:        &agent.Engine{ToolOutputTokenLimit: 10_000, Delegator: delegator},
		agentCallTool: agenttools.NewAgentCallTool(nil, specReg, nil),
		specRegistry:  specReg,
		userSpecRegs:  map[int64]*specialists.Registry{42: userReg},
	}

	a.refreshToolOutputRuntime()

	assert.Equal(t, 40_000, a.engine.ToolOutputTokenLimit)
	sp, ok := specReg.Get("s1")
	require.True(t, ok)
	assert.Equal(t, 40_000, sp.ToolOutputTokenLimit)
	sp, ok = userReg.Get("u1")
	require.True(t, ok)
	assert.Equal(t, 40_000, sp.ToolOutputTokenLimit)
}
