package web

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/sandbox"

	"github.com/stretchr/testify/require"
)

func TestScreenshotOutputHonorsSandboxMode(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "nested", "screenshot.png")
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		ctx := sandbox.WithSandboxMode(context.Background(), mode)
		path, err := saveScreenshot(ctx, base, target, []byte("png fixture"))
		if mode != config.SandboxModeOff {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, target, path)
		data, err := os.ReadFile(target)
		require.NoError(t, err)
		require.Equal(t, "png fixture", string(data))
	}
}
