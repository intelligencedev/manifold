package tools

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDisabledRegistryRefusesEverything(t *testing.T) {
	t.Parallel()
	reg := ApplyTopLevelPolicy(NewRegistry(), false, nil)
	reg.Register(overlayTool{name: "ask_agent", description: "ask"})
	require.Empty(t, reg.Schemas())
	out, err := reg.Dispatch(t.Context(), "ask_agent", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.Contains(t, string(out), "error")
	for _, name := range []string{"ask_agent", "agent_call", "delegate_to_team"} {
		require.False(t, AllowsDelegation(reg, name), name)
		require.False(t, AllowsDelegation(NewOverlayRegistry(reg), name), "overlay over disabled: %s", name)
	}
	// An ordinary empty registry keeps the engine-capability default.
	require.True(t, AllowsDelegation(NewRegistry(), "ask_agent"))
}
