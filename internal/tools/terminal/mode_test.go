package terminal

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"manifold/internal/config"
	"manifold/internal/sandbox"

	"github.com/stretchr/testify/require"
)

func TestOffModeTerminalExternalExecutionReportsPolicyAndMode(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix fixture")
	}
	base, outside := t.TempDir(), t.TempDir()
	script := filepath.Join(outside, "external")
	target := filepath.Join(outside, "output")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' ok > \"$1\"\n"), 0700))
	cfg := managerTestConfig(config.ExecConfig{}, script)
	cfg.Sandbox.Mode = config.SandboxModeOff
	manager := NewManager(cfg, base)
	defer manager.Close()
	ctx := sandbox.WithSessionID(sandbox.WithBaseDir(context.Background(), base), "off-session")
	result, err := manager.Start(ctx, StartRequest{Command: script, Args: []string{target}})
	require.NoError(t, err)
	require.True(t, result.OK)
	require.False(t, result.Sandboxed)
	require.Equal(t, config.SandboxModeOff, result.SandboxMode)
	require.Equal(t, "allow", result.Decision)
	require.NotEmpty(t, result.PolicyID)
	waitUntil(t, func() bool { _, err := os.Stat(target); return err == nil })
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "ok", string(data))
}

func TestTerminalPreservesPreparedCleanup(t *testing.T) {
	requireCommand(t, "echo")
	called := false
	manager := NewManager(managerTestConfig(config.ExecConfig{}, "echo"), t.TempDir())
	defer manager.Close()
	prepared, err := manager.prepareStart(testContext(t, "cleanup"), StartRequest{Command: "echo"})
	require.NoError(t, err)
	prepared.cleanup = func() { called = true }
	session, err := manager.startSessionLocked(prepared, StartRequest{}, time.Now())
	require.NoError(t, err)
	require.NotNil(t, session.cleanup)
	select {
	case <-session.done:
		require.Zero(t, *session.info().ExitCode)
	case <-time.After(3 * time.Second):
		t.Fatal("session did not finish cleanup")
	}
	require.True(t, called)
}
