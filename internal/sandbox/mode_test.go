package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestProcessModeIsImmutable(t *testing.T) {
	if raw := os.Getenv("MANIFOLD_TEST_PROCESS_MODE"); raw != "" {
		mode := config.SandboxMode(raw)
		require.NoError(t, SetProcessSandboxMode(mode))
		require.NoError(t, SetProcessSandboxMode(mode))
		for _, other := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
			if other != mode {
				require.Error(t, SetProcessSandboxMode(other))
			}
			ctx := WithSandboxMode(WithBaseDir(context.Background(), t.TempDir()), other)
			// Request/delegate contexts and a reloaded config cannot transition a
			// running process, in either direction. Fresh background roots agree.
			require.Equal(t, mode, EffectiveSandboxMode(ctx, other))
			require.Equal(t, mode, EffectiveSandboxMode(context.Background(), other))
		}
		return
	}
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProcessModeIsImmutable$")
		cmd.Env = append(os.Environ(), "MANIFOLD_TEST_PROCESS_MODE="+string(mode))
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s: %s", mode, out)
	}
}

func TestResolveToolPathModes(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	relative, err := filepath.Rel(base, outside)
	require.NoError(t, err)
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		for _, input := range []string{outside, relative} {
			result, err := ResolveToolPath(context.Background(), mode, base, input, false)
			if mode == config.SandboxModeOff {
				require.NoError(t, err)
				require.Equal(t, outside, result.Full)
			} else {
				require.Error(t, err)
			}
		}
	}
	_, err = ResolveToolPath(context.Background(), "", base, "", false)
	require.Error(t, err)
	_, err = ResolveToolPath(context.Background(), config.SandboxModeOff, "", "file", false)
	require.Error(t, err)
	root := filepath.VolumeName(base) + string(filepath.Separator)
	relRoot, err := filepath.Rel(base, root)
	require.NoError(t, err)
	_, err = ResolveToolPath(context.Background(), config.SandboxModeOff, base, relRoot, false)
	require.ErrorContains(t, err, "filesystem root")
	require.True(t, PathConfinementEnabled(context.Background(), ""))
	require.True(t, OSSandboxEnabled(context.Background(), ""))
	require.Equal(t, config.SandboxModeEnforced, EffectiveSandboxMode(WithSandboxMode(context.Background(), config.SandboxModeOff), "invalid"))
}

func TestConfinedAbsolutePatchPathStillChecksSymlinks(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	link := filepath.Join(base, "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Skip(err)
	}
	_, err := ResolveToolPath(context.Background(), config.SandboxModePermissive, base, filepath.Join(link, "file"), true)
	require.Error(t, err)
}
