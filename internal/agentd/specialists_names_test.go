package agentd

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	persist "manifold/internal/persistence"
	"manifold/internal/tools"
)

type renamedTool struct{}

func (renamedTool) Name() string               { return "brave_web_search" }
func (renamedTool) Aliases() []string          { return []string{"brave_brave_web_search"} }
func (renamedTool) JSONSchema() map[string]any { return map[string]any{} }
func (renamedTool) Call(context.Context, json.RawMessage) (any, error) {
	return nil, nil
}

func TestSpecialistResponseUsesCurrentToolNames(t *testing.T) {
	t.Parallel()
	a := &app{baseToolRegistry: tools.NewRegistry()}
	a.baseToolRegistry.Register(renamedTool{})

	saved := []string{"brave_brave_web_search", "offline_tool", "brave_web_search"}
	got := a.specialistForResponse(persist.Specialist{AllowTools: saved})
	require.Equal(t, []string{"brave_web_search", "offline_tool"}, got.AllowTools)
	require.Equal(t, "brave_brave_web_search", saved[0], "the stored list must not change")
	require.Nil(t, a.specialistForResponse(persist.Specialist{}).AllowTools)
}
