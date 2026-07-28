package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConfigureDesktopRuntimeFindsPackagedMCPConfig(t *testing.T) {
	home := t.TempDir()
	appRoot := filepath.Join(t.TempDir(), "Manifold.app")
	executable := filepath.Join(appRoot, "Contents", "MacOS", "Manifold")
	resourceConfig := filepath.Join(appRoot, "Contents", "Resources", "mcp.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(executable), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(resourceConfig), 0o755))
	require.NoError(t, os.WriteFile(resourceConfig, []byte("servers: []\n"), 0o600))
	t.Setenv("HOME", home)
	t.Setenv(mcpConfigEnvironment, "")
	t.Setenv(mcpEnvFileEnvironment, "")

	require.NoError(t, configureDesktopRuntime(executable))
	require.Equal(t, resourceConfig, os.Getenv(mcpConfigEnvironment))
}

func TestConfigureDesktopRuntimePrefersUserConfigAndEnvironment(t *testing.T) {
	home := t.TempDir()
	manifoldHome := filepath.Join(home, ".manifold")
	userMCPConfig := filepath.Join(manifoldHome, "mcp.yaml")
	userEnvFile := filepath.Join(manifoldHome, ".env")
	require.NoError(t, os.MkdirAll(manifoldHome, 0o700))
	require.NoError(t, os.WriteFile(userMCPConfig, []byte("env:\n  DESKTOP_TEST_VALUE: ${DESKTOP_TEST_VALUE}\n"), 0o600))
	require.NoError(t, os.WriteFile(userEnvFile, []byte("DESKTOP_TEST_VALUE=user\n"), 0o600))
	t.Setenv("HOME", home)
	t.Setenv(mcpConfigEnvironment, "")
	t.Setenv(mcpEnvFileEnvironment, "")
	require.NoError(t, os.Unsetenv("DESKTOP_TEST_VALUE"))
	t.Cleanup(func() {
		require.NoError(t, os.Unsetenv("DESKTOP_TEST_VALUE"))
	})

	require.NoError(t, configureDesktopRuntime("/Applications/Manifold.app/Contents/MacOS/Manifold"))
	require.Equal(t, userMCPConfig, os.Getenv(mcpConfigEnvironment))
	require.Equal(t, "user", os.Getenv("DESKTOP_TEST_VALUE"))
}

func TestConfigureDesktopRuntimePreservesExplicitOverrides(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(mcpConfigEnvironment, "/explicit/mcp.yaml")
	t.Setenv(mcpEnvFileEnvironment, "")

	require.NoError(t, configureDesktopRuntime("/Applications/Manifold.app/Contents/MacOS/Manifold"))
	require.Equal(t, "/explicit/mcp.yaml", os.Getenv(mcpConfigEnvironment))
}

func TestConfigureDesktopRuntimeFindsDevelopmentEnvironment(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	executable := filepath.Join(root, "dist", "Manifold.app", "Contents", "MacOS", "Manifold")
	mcpConfig := filepath.Join(root, "mcp.yaml")
	envFile := filepath.Join(root, ".env")
	require.NoError(t, os.MkdirAll(filepath.Dir(executable), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module manifold\n"), 0o600))
	require.NoError(t, os.WriteFile(mcpConfig, []byte("env:\n  DESKTOP_TEST_VALUE: ${DESKTOP_TEST_VALUE}\n"), 0o600))
	require.NoError(t, os.WriteFile(envFile, []byte("DESKTOP_TEST_VALUE=development\nMANIFOLD_SECRETS_KEY=must-not-load\n"), 0o600))
	t.Setenv("HOME", home)
	t.Setenv(mcpConfigEnvironment, "")
	t.Setenv(mcpEnvFileEnvironment, "")
	require.NoError(t, os.Unsetenv("DESKTOP_TEST_VALUE"))
	require.NoError(t, os.Unsetenv("MANIFOLD_SECRETS_KEY"))
	t.Cleanup(func() {
		require.NoError(t, os.Unsetenv("DESKTOP_TEST_VALUE"))
		require.NoError(t, os.Unsetenv("MANIFOLD_SECRETS_KEY"))
	})

	require.NoError(t, configureDesktopRuntime(executable))
	require.Equal(t, mcpConfig, os.Getenv(mcpConfigEnvironment))
	require.Equal(t, "development", os.Getenv("DESKTOP_TEST_VALUE"))
	require.Empty(t, os.Getenv("MANIFOLD_SECRETS_KEY"))
}

type fakeSecretSource struct{ values map[string]string }

func (f fakeSecretSource) Load(name string) (string, bool, error) {
	v, ok := f.values[name]
	return v, ok, nil
}

func TestResolveDesktopMCPSecretsSetsMissingVars(t *testing.T) {
	dir := t.TempDir()
	mcpPath := filepath.Join(dir, "mcp.yaml")
	require.NoError(t, os.WriteFile(mcpPath, []byte("env:\n  BRAVE_API_KEY: \"${MANIFOLD_TEST_BRAVE_KEY}\"\n"), 0o600))

	// Ensure the var is unset in this process before resolution.
	require.Empty(t, os.Getenv("MANIFOLD_TEST_BRAVE_KEY"))
	t.Cleanup(func() { _ = os.Unsetenv("MANIFOLD_TEST_BRAVE_KEY") })

	src := fakeSecretSource{values: map[string]string{"MANIFOLD_TEST_BRAVE_KEY": "secret-123"}}
	require.NoError(t, resolveDesktopMCPSecrets(mcpPath, src))
	require.Equal(t, "secret-123", os.Getenv("MANIFOLD_TEST_BRAVE_KEY"))
}

func TestResolveDesktopMCPSecretsKeepsExistingEnv(t *testing.T) {
	dir := t.TempDir()
	mcpPath := filepath.Join(dir, "mcp.yaml")
	require.NoError(t, os.WriteFile(mcpPath, []byte("env:\n  K: \"${MANIFOLD_TEST_PRESENT}\"\n"), 0o600))
	t.Setenv("MANIFOLD_TEST_PRESENT", "from-env")

	src := fakeSecretSource{values: map[string]string{"MANIFOLD_TEST_PRESENT": "from-store"}}
	require.NoError(t, resolveDesktopMCPSecrets(mcpPath, src))
	require.Equal(t, "from-env", os.Getenv("MANIFOLD_TEST_PRESENT")) // existing env wins
}
