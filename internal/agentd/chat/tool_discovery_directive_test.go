package chat

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// The directive must ride in the user turn, and only when discovery is actually
// active for that agent.
func TestUserPromptContextWithDiscoveryDirective(t *testing.T) {
	cfg := &config.Config{}

	t.Run("appended when tools and discovery are on", func(t *testing.T) {
		got := userPromptContextWithDiscovery(cfg, "[specialists]\ncatalog\n[/specialists]", true, true)
		require.Contains(t, got, "catalog")
		require.Contains(t, got, "[tool_discovery_directive]")
	})

	t.Run("absent when discovery is off", func(t *testing.T) {
		got := userPromptContextWithDiscovery(cfg, "catalog", true, false)
		require.Equal(t, "catalog", got)
	})

	t.Run("absent when tools are off", func(t *testing.T) {
		got := userPromptContextWithDiscovery(cfg, "catalog", false, true)
		require.Equal(t, "catalog", got)
	})

	t.Run("works from empty context", func(t *testing.T) {
		got := userPromptContextWithDiscovery(cfg, "", true, true)
		require.Contains(t, got, "[tool_discovery_directive]")
	})

	t.Run("honors the configured override", func(t *testing.T) {
		custom := &config.Config{}
		custom.PromptOverrides.ToolDiscoveryDirective = "[tool_discovery_directive]\nalways search\n[/tool_discovery_directive]"
		got := userPromptContextWithDiscovery(custom, "", true, true)
		require.Contains(t, got, "always search")
	})
}
