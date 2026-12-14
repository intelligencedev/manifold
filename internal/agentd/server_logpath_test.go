package agentd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func TestResolveServerLogPath(t *testing.T) {
	t.Run("desktop ignores a legacy path", func(t *testing.T) {
		require.Equal(t, config.DefaultLogPath(), resolveServerLogPath("/custom/x.log", true))
		require.Equal(t, "/custom/x.log", resolveServerLogPath("/custom/x.log", false))
	})
	t.Run("web server keeps empty path (stdout)", func(t *testing.T) {
		require.Equal(t, "", resolveServerLogPath("", false))
	})
	t.Run("desktop defaults to manifold log", func(t *testing.T) {
		require.Equal(t, config.DefaultLogPath(), resolveServerLogPath("", true))
	})
}
