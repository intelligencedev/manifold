package agentd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/agents"
	"manifold/internal/computeruse/controller"
	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/tools"
)

func TestDesktopControlIsGivenPerAgent(t *testing.T) {
	t.Parallel()
	store := databases.NewMemoryAgentsStore()
	require.NoError(t, store.Init(t.Context()))
	a := &app{specStore: store}
	for _, sp := range []persist.Agent{
		{Name: "allowed", DesktopControl: true},
		{Name: "reader", EnableTools: true, AllowTools: []string{"file_read"}},
	} {
		_, err := store.Upsert(t.Context(), systemUserID, sp)
		require.NoError(t, err)
	}
	may := func(target chatDispatchTarget) bool {
		return a.mayControlDesktop(t.Context(), systemUserID, target)
	}
	require.True(t, may(chatDispatchTarget{AgentName: "allowed"}))
	require.False(t, may(chatDispatchTarget{AgentName: "allowed", TeamName: "ops"}))
	require.False(t, may(chatDispatchTarget{AgentName: "reader"}))
	require.False(t, may(chatDispatchTarget{AgentName: "missing"}))
	require.False(t, may(chatDispatchTarget{}), "the main agent was never saved")

	_, err := store.Upsert(t.Context(), systemUserID, persist.Agent{Name: agents.OrchestratorName, DesktopControl: true})
	require.NoError(t, err)
	require.True(t, may(chatDispatchTarget{}))
	require.True(t, may(chatDispatchTarget{AgentName: "Orchestrator"}))
	require.False(t, (&app{}).mayControlDesktop(t.Context(), systemUserID, chatDispatchTarget{}))
	a.specStore = failingAgentsStore{store}
	require.False(t, may(chatDispatchTarget{AgentName: "allowed"}))
}

type failingAgentsStore struct{ persist.AgentsStore }

func (failingAgentsStore) GetForDisplay(context.Context, int64, string) (persist.Agent, bool, error) {
	return persist.Agent{DesktopControl: true}, true, errors.New("unreadable")
}

// The switch is explicit, so it also holds for an agent without other tools.
func TestDesktopControlNeedsNoOtherTool(t *testing.T) {
	t.Parallel()
	var h desktopHost
	h.current.Store(&controller.Desktop{})
	req := chatRunRequest{DesktopLocal: true, SessionID: "a"}
	eng := &agent.Engine{Tools: tools.NewRegistry()}
	h.attach(eng, req)
	require.Equal(t, []string{"desktop_control"}, tools.SchemaNames(eng.Tools))

	req.DesktopLocal = false
	eng = &agent.Engine{Tools: tools.NewRegistry()}
	h.attach(eng, req)
	require.Empty(t, tools.SchemaNames(eng.Tools))
}

func TestChatMessageKeepsDesktopOnlyForAllowedAgents(t *testing.T) {
	t.Parallel()
	store := databases.NewMemoryAgentsStore()
	require.NoError(t, store.Init(t.Context()))
	for _, sp := range []persist.Agent{{Name: "allowed", DesktopControl: true}, {Name: "reader"}} {
		_, err := store.Upsert(t.Context(), systemUserID, sp)
		require.NoError(t, err)
	}
	for _, tc := range []struct {
		query       string
		local, want bool
	}{
		{"?agent=allowed", true, true},
		{"?agent=allowed", false, false},
		{"?agent=reader", true, false},
		{"?agent=allowed&team=ops", true, false},
		{"", true, false},
	} {
		a := &app{cfg: &config.Config{}, chatStore: newPromptHandlerChatStore(), specStore: store}
		r := httptest.NewRequest(http.MethodPost, "/agent/run"+tc.query, nil)
		w := httptest.NewRecorder()
		state, ok := a.prepareChatHandlerState(w, r, chatRunRequest{Prompt: "hello", SessionID: "sess", DesktopLocal: tc.local})
		require.True(t, ok, w.Body.String())
		require.Equal(t, tc.want, state.RunRequest.DesktopLocal, tc.query)
	}
}
