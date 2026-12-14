package codeqa

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestRunnerOffModeLookupUsesParentPATHAndKeepsAllowlist(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix fixture")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "external-probe")
	require.NoError(t, os.WriteFile(file, []byte("#!/bin/sh\n"), 0700))
	t.Setenv("PATH", dir)
	runner := NewCLICommandRunner(nil, []string{"external-probe"}).WithSandboxMode(config.SandboxModeOff)
	got, err := runner.LookPath("external-probe")
	require.NoError(t, err)
	require.Equal(t, file, got)
	_, err = runner.LookPath("unlisted")
	require.ErrorContains(t, err, "not allowed")
}
