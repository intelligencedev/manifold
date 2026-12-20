package main

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDesktopEnvironment(t *testing.T) {
	// A dedicated process ensures neither the test runner nor later tests
	// inherit changes to shell discovery or provider configuration.
	const child = "MANIFOLD_ENV_TEST"
	if os.Getenv(child) == "" {
		exe, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestDesktopEnvironment$")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SHELL", "/nonexistent/fixture")
	keys := []string{
		"OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS", "OPENAI_ORG_ID", "ANTHROPIC_AUTH_TOKEN",
		"GOOGLE_GENAI_USE_VERTEXAI", "GOOGLE_GEMINI_BASE_URL", "GEMINI_API_KEY",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "MANIFOLD_SECRETS_KEY", "MCP_OAUTH_CLIENT_SECRET",
		"MANIFOLD_DESKTOP_BACKEND_URL", "MANIFOLD_CONFIG", "MANIFOLD_SANDBOX_MODE", "UNKNOWN_PRIVATE_VALUE",
	}
	for _, key := range keys {
		t.Setenv(key, "decoy")
	}
	path := os.Getenv("PATH")
	const flag = "MANIFOLD_FEATURE_COMPUTER_USE"
	t.Setenv(flag, "1")
	enabled, err := configureDesktopRuntime()
	require.NoError(t, err)
	require.True(t, enabled)
	require.Empty(t, os.Getenv(flag))
	require.Equal(t, home, os.Getenv("HOME"))
	require.Equal(t, home, os.Getenv("USERPROFILE"))
	require.Equal(t, path, os.Getenv("PATH"))
	for _, key := range keys {
		_, ok := os.LookupEnv(key)
		require.False(t, ok, key)
	}
}
