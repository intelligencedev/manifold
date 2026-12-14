package imagetool

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/sandbox"

	"github.com/stretchr/testify/require"
)

func TestDescribeImageReadsOutsideOnlyInOffMode(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.png")
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	require.NoError(t, os.WriteFile(target, buf.Bytes(), 0600))
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		ctx := sandbox.WithSandboxMode(context.Background(), mode)
		data, err := readDescribeImage(ctx, base, target)
		if mode != config.SandboxModeOff {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, "image/png", data.mime)
		require.NotEmpty(t, data.base64)
	}
}
