package agentd

import (
	"context"
	cu "manifold/internal/computeruse"
	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/realtime"
	"testing"

	"github.com/stretchr/testify/require"
)

type pilotChat struct {
	persistence.ChatStore
	s persistence.ChatSession
}

func (c pilotChat) GetSession(context.Context, *int64, string) (persistence.ChatSession, error) {
	return c.s, nil
}

type pilotSpecs struct{ persistence.AgentsStore }

func (pilotSpecs) GetForDisplay(context.Context, int64, string) (persistence.Agent, bool, error) {
	return persistence.Agent{BaseURL: "http://localhost:9999/v1", Model: "local"}, true, nil
}
func (p pilotSpecs) GetByName(ctx context.Context, id int64, name string) (persistence.Agent, bool, error) {
	v, _, _ := p.GetForDisplay(ctx, id, name)
	v.APIKey = "private-key"
	return v, true, nil
}
func TestDesktopRoutesUseLocalChatAndExistingModels(t *testing.T) {
	a := &app{cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: "http://127.0.0.1:8000/v1/systemone", Model: "choices"}}, specStore: pilotSpecs{}}
	s := &Server{app: a}
	chat := pilotChat{s: persistence.ChatSession{Kind: "chat", ID: "c", ProjectID: "proj", ActiveAgent: "local"}}
	a.chatStore = chat
	route, e := s.DesktopRoutes(t.Context(), "c", false)
	require.NoError(t, e)
	require.Equal(t, "proj", route.Project)
	require.Equal(t, "choices", route.SelectorModel)
	require.Equal(t, "systemone", route.SelectorProtocol)
	require.Empty(t, route.Vision.APIKey)
	route, e = s.DesktopRoutes(t.Context(), "c", true)
	require.NoError(t, e)
	require.Equal(t, "private-key", route.Vision.APIKey)
	chat.s.Kind = "pulse"
	a.chatStore = chat
	_, e = s.DesktopRoutes(t.Context(), "c", true)
	require.Error(t, e)
}
func TestConfiguredDesktopPrimaryAndRemote(t *testing.T) {
	cfg := &config.Config{Decisions: config.DecisionsConfig{Endpoint: "https://example.com/v1/decisions", Model: "configured-decider"}}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.Model = "selected-primary"
	cfg.LLMClient.OpenAI.BaseURL = "http://localhost:8080/v1"
	cfg.LLMClient.OpenAI.APIKey = "secret"
	a := &app{cfg: cfg, chatStore: pilotChat{s: persistence.ChatSession{Kind: "chat", ID: "c"}}}
	s := &Server{app: a}
	r, e := s.DesktopRoutes(t.Context(), "c", false)
	require.NoError(t, e)
	require.Equal(t, "selected-primary", r.Vision.DefaultModel)
	require.Empty(t, r.Vision.APIKey)
	require.Equal(t, "configured-decider", r.SelectorModel)
	require.Equal(t, "openai", r.SelectorProtocol)
	cfg.LLMClient.OpenAI.Model = "changed"
	r, e = s.DesktopRoutes(t.Context(), "c", true)
	require.NoError(t, e)
	require.Equal(t, "changed", r.Vision.DefaultModel)
	require.Equal(t, "secret", r.Vision.APIKey)
}

func TestDesktopRoutesWithoutDecisions(t *testing.T) {
	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.Model = "vision-model"
	cfg.LLMClient.OpenAI.BaseURL = "http://localhost:8080/v1"
	a := &app{cfg: cfg, chatStore: pilotChat{s: persistence.ChatSession{Kind: "chat", ID: "c"}}}
	s := &Server{app: a}
	r, e := s.DesktopRoutes(t.Context(), "c", false)
	require.NoError(t, e)
	require.Equal(t, "vision-model", r.Vision.DefaultModel)
}

func TestDesktopRoutesUsesConfiguredOmniVisionProfile(t *testing.T) {
	t.Cleanup(cu.ResetRuntimeFlags)
	cu.ApplyRuntimeFlags(cu.Settings{VisionProfileID: "omni-1"})

	cfg := &config.Config{
		Realtime: config.RealtimeConfig{
			Profiles: []config.RealtimeProfile{
				{
					ID:       "omni-1",
					Name:     "MiniCPM-o (llama.cpp-omni)",
					Adapter:  realtime.AdapterLlamaCPPOmni,
					Endpoint: "ws://192.168.1.7:19095/backend",
				},
			},
		},
	}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.Model = "fallback-model"
	cfg.LLMClient.OpenAI.BaseURL = "http://localhost:8080/v1"

	a := &app{cfg: cfg, chatStore: pilotChat{s: persistence.ChatSession{Kind: "chat", ID: "c"}}}
	s := &Server{app: a}
	r, err := s.DesktopRoutes(t.Context(), "c", true)
	require.NoError(t, err)
	require.Equal(t, "fallback-model", r.ChatModel)
	require.Equal(t, "ws://192.168.1.7:19095/backend", r.Vision.BaseURL)
	require.Equal(t, "MiniCPM-o (llama.cpp-omni)", r.Vision.DefaultModel)
	require.Empty(t, r.Vision.APIKey, "chat agent API key must not leak to unauthenticated omni override")
}
