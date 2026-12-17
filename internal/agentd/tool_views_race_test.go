package agentd

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/config"
	"manifold/internal/tools"
)

// Settings, MCP and Warpp changes rebuild the shared tool views while chats
// read them. Each reader must see one complete generation.
func TestToolViewsRefreshWhileChatsRead(t *testing.T) {
	t.Parallel()
	base := tools.NewRegistry()
	base.Register(staticTool{name: "file_read", description: "read"})
	a := &app{cfg: &config.Config{EnableTools: true}, baseToolRegistry: base, engine: &agent.Engine{}}
	a.refreshToolDiscoveryIndex()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(a.refreshToolDiscoveryIndex)
		wg.Go(func() { require.NotNil(t, a.chatToolRegistry(true, nil, nil)) })
		wg.Go(func() { require.NotNil(t, a.chatDeps().ToolIndex) })
		wg.Go(func() { require.NotNil(t, a.cloneEngine().Tools) })
		wg.Go(func() { require.NotNil(t, a.warppToolRegistry()) })
	}
	wg.Wait()
}
