package agentd

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/specialists"
	"manifold/internal/tools"
)

type teamTraceLog []agent.AgentTrace

func (events *teamTraceLog) Trace(event agent.AgentTrace) { *events = append(*events, event) }

func teamForRun(t *testing.T) *app {
	t.Helper()
	a := newSpecialistTeamTestApp()
	a.cfg.LLMClient = config.LLMClientConfig{Provider: "local", OpenAI: config.OpenAIConfig{Model: "fixture", BaseURL: "http://127.0.0.1:1/v1"}}
	a.cfg.MaxSteps = 3
	for _, name := range []string{"lead", "member", "outside_fixture_z49"} {
		_, err := a.specStore.Upsert(t.Context(), systemUserID, persistence.Specialist{Name: name, Provider: "local", Model: "fixture"})
		require.NoError(t, err)
	}
	_, err := a.createTeamForUser(t.Context(), systemUserID, persistence.SpecialistTeam{Name: "ops", OrchestratorName: "lead", Members: []string{"lead", "member"}})
	require.NoError(t, err)
	return a
}

func TestDelegationNeedsLiveRegistry(t *testing.T) {
	t.Parallel()
	a := teamForRun(t)
	a.specRegistry = nil
	ctx := t.Context()
	for _, build := range []func(context.Context, chatpkg.BuildRequest) chatpkg.BuildResult{a.chatDeps().BuildTeam, a.chatDeps().BuildSpecialist} {
		result := build(ctx, chatpkg.BuildRequest{Name: "ops", Owner: systemUserID})
		require.ErrorContains(t, result.Err, "registry unavailable")
		require.Equal(t, http.StatusInternalServerError, result.StatusCode)
		require.Nil(t, result.Engine)
	}
}

func TestRunTeamUsesOnlyConfiguredMembers(t *testing.T) {
	t.Parallel()
	a := teamForRun(t)
	var requests int
	a.httpClient = newTestHTTPClient(func(r *http.Request) *http.Response {
		requests++
		require.Equal(t, "127.0.0.1:1", r.URL.Host)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NotContains(t, string(body), "outside_fixture_z49")
		require.Contains(t, string(body), "fixture prompt")
		raw := "data: " + `{"choices":[{"index":0,"delta":{"role":"assistant","content":"fixture answer"},"finish_reason":null}]}` + "\n\ndata: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
		return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(raw))}
	})
	list, err := a.specStore.List(t.Context(), systemUserID)
	require.NoError(t, err)
	a.specRegistry = specialists.NewRegistry(a.cfg.LLMClient, specialists.ConfigsFromStore(list), a.httpClient, tools.NewRegistry())
	for _, tc := range []struct {
		team, prompt string
		user         int64
	}{
		{"", "prompt", 0}, {"ops", " ", 0}, {"absent", "prompt", 0}, {"ops", "prompt", 81},
	} {
		_, err := a.RunTeam(t.Context(), agent.TeamDelegateRequest{TeamName: tc.team, UserID: tc.user, Prompt: tc.prompt}, nil)
		require.Error(t, err)
	}
	require.Zero(t, requests)
	build := a.chatDeps().BuildTeam(t.Context(), chatpkg.BuildRequest{Name: "ops", Owner: systemUserID})
	require.NoError(t, build.Err)
	require.NotNil(t, build.Engine.Delegator)
	for _, agentName := range []string{"outside_fixture_z49", "lead"} {
		_, err := build.Engine.Delegator.Run(t.Context(), agent.DelegateRequest{AgentName: agentName, Prompt: "not dispatched", UserID: systemUserID}, nil)
		require.Error(t, err)
	}
	require.Zero(t, requests)
	var trace teamTraceLog
	req := agent.TeamDelegateRequest{TeamName: " ops ", Prompt: "fixture prompt", UserID: systemUserID, Depth: 1, TimeoutSeconds: 5, DisableEvolvingMemory: true, DisableBeliefMemory: true}
	result, err := a.RunTeam(t.Context(), req, &trace)
	require.NoError(t, err)
	require.Equal(t, "fixture answer", result)
	require.Equal(t, 1, requests)
	require.NotEmpty(t, trace)
	for _, ev := range trace {
		require.Equal(t, "ops", ev.Team)
	}
	require.Equal(t, "agent_final", trace[len(trace)-1].Type)
	req.TimeoutMS = 100
	stop, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = a.RunTeam(stop, req, &trace)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, requests)
}
