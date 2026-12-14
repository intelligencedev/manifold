package cli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestOffModeRunsExternalExecutableAndRetainsLimits(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix fixture")
	}
	base, outside := t.TempDir(), t.TempDir()
	script := filepath.Join(outside, "external")
	target := filepath.Join(outside, "output")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' ok > \"$1\"\nprintf 'long output'\n"), 0700))
	cfg := testExecConfig(config.ExecCommandRule{Decision: "allow", Pattern: []string{script}})
	cfg.Sandbox.Mode = config.SandboxModeOff
	cfg.MaxCommandSeconds = 30
	executor := NewExecutor(cfg, base, 4)
	result, err := executor.Run(context.Background(), ExecRequest{Command: script, Args: []string{target}})
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result)
	require.False(t, result.Sandboxed)
	require.Equal(t, config.SandboxModeOff, result.SandboxMode)
	require.True(t, result.Truncated)
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "ok", string(data))

	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nwhile :; do :; done\n"), 0700))
	result, err = executor.Run(context.Background(), ExecRequest{Command: script, Timeout: 50 * time.Millisecond})
	require.NoError(t, err)
	require.False(t, result.OK, "timeout must still terminate the child")
}
