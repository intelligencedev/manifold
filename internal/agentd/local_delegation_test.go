package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agent/inputrequest"
	"manifold/internal/config"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
)

type localCallRecorder struct {
	calls      int
	specialist agent.DelegateRequest
	team       agent.TeamDelegateRequest
	deadline   time.Time
}

func (r *localCallRecorder) Run(ctx context.Context, req agent.DelegateRequest, _ agent.AgentTracer) (string, error) {
	r.calls++
	r.specialist = req
	r.deadline, _ = ctx.Deadline()
	return `{"value":"done"}`, nil
}
func (r *localCallRecorder) RunTeam(ctx context.Context, req agent.TeamDelegateRequest, _ agent.AgentTracer) (string, error) {
	r.calls++
	r.team = req
	r.deadline, _ = ctx.Deadline()
	return "team done", nil
}

func TestLocalDelegationUsesOnlyCallerScope(t *testing.T) {
	t.Parallel()
	registry := tools.NewRegistry()
	local := &localDelegation{}
	recorder := &localCallRecorder{}
	registerSpecialistTools(&config.Config{}, &http.Client{}, local, registry, nil, nil)
	parent := sandbox.WithProjectID(t.Context(), "project")
	parent = sandbox.WithObjectiveID(parent, "objective")
	parent = sandbox.WithSessionID(parent, "session")
	parent = inputrequest.WithRunMetadata(parent, inputrequest.RunMetadata{ToolID: "tool-call", Agent: "research", Depth: 2})
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	dispatch := func(ctx context.Context, name, args string) map[string]any {
		t.Helper()
		b, err := registry.Dispatch(ctx, name, json.RawMessage(args))
		require.NoError(t, err)
		var m map[string]any
		require.NoError(t, json.Unmarshal(b, &m))
		return m
	}
	const ask = `{"to":"editor","prompt":"go","timeout_ms":1500,"history":[{"role":"user","content":"draft"}]}`
	require.Equal(t, false, dispatch(ctx, "ask_agent", ask)["ok"])
	local.engine = func() *agent.Engine {
		return &agent.Engine{Tools: registry, Delegator: recorder, TeamDelegator: recorder}
	}
	for _, schema := range registry.Schemas() {
		if schema.Name == "ask_agent" || schema.Name == "delegate_to_team" {
			require.NotContains(t, schema.Description, "HTTP")
			require.NotContains(t, schema.Parameters["properties"], "project_id")
		}
	}
	got := dispatch(ctx, "ask_agent", ask)
	require.Equal(t, true, got["ok"])
	require.Equal(t, "editor", got["to"])
	require.Equal(t, map[string]any{"result": map[string]any{"value": "done"}}, got["response"])
	require.Equal(t, "project", recorder.specialist.ProjectID)
	require.Equal(t, "objective", recorder.specialist.ObjectiveID)
	require.Equal(t, "session", recorder.specialist.SessionID)
	require.Equal(t, 3, recorder.specialist.Depth)
	require.Len(t, recorder.specialist.History, 1)
	require.Equal(t, "tool-call", recorder.specialist.CallID)
	require.WithinDuration(t, time.Now().Add(1500*time.Millisecond), recorder.deadline, time.Second)
	got = dispatch(ctx, "delegate_to_team", `{"team":"reviewers","prompt":"check","timeout_ms":60000}`)
	require.Equal(t, map[string]any{"result": "team done"}, got["response"])
	require.Equal(t, "reviewers", recorder.team.TeamName)
	require.Equal(t, "project", recorder.team.ProjectID)
	require.Equal(t, "session", recorder.team.SessionID)
	deadline, _ := ctx.Deadline()
	require.Equal(t, deadline, recorder.deadline)
	for _, name := range []string{"ask_agent", "delegate_to_team"} {
		for _, field := range []string{"project_id", "objective_id", "session_id", "room_id"} {
			require.Equal(t, false, dispatch(ctx, name, `{"team":"t","prompt":"no","original":true,"`+field+`":"other"}`)["ok"])
		}
		require.Equal(t, false, dispatch(sandbox.WithUserID(ctx, 77), name, ask)["ok"])
	}
	cancel()
	require.Equal(t, false, dispatch(ctx, "ask_agent", ask)["ok"])
	require.Equal(t, 2, recorder.calls)
}
