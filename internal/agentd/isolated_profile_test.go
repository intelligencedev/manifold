package agentd

import (
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/profile"
	"manifold/internal/secrets"

	"github.com/stretchr/testify/require"
)

func TestIsolatedDesktopProfile(t *testing.T) {
	// A successful launch freezes the process-wide sandbox policy. Keep that
	// launch in its own test process so no other test inherits the policy.
	const child = "MANIFOLD_TEST_ISOLATED_PROFILE"
	if os.Getenv(child) != "1" {
		exe, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestIsolatedDesktopProfile$")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cwd := t.TempDir()
	t.Chdir(cwd)
	root := filepath.Join(home, ".manifold")
	lock := func() *profile.Lock {
		l, err := profile.Claim(t.Context(), filepath.Join(root, "run"))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, l.Release()) })
		require.NoError(t, l.ActivateDesktop())
		return l
	}
	prior := lock()
	require.NoError(t, prior.CreateLocal())
	require.NoError(t, prior.Release())
	for _, dir := range []string{root, cwd} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("databases: [invalid"), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY=fixture-from-file"), 0600))
	}
	t.Setenv(config.EnvConfigPath, filepath.Join(root, "config.yaml"))
	t.Setenv("OPENAI_API_KEY", "fixture-key")
	t.Setenv("TYPESAFE_API_KEY", "fixture-key")
	t.Setenv(config.SandboxModeEnvVar, "invalid")
	t.Setenv("SPECIALISTS_CONFIG", filepath.Join(root, "config.yaml"))
	lock()
	local := filepath.Join(root, "local-profile-v1")
	require.NoError(t, loadEnv())
	cfg, err := config.Load()
	require.NoError(t, err)
	require.Empty(t, cfg.LLMClient.OpenAI.APIKey)
	require.Empty(t, cfg.Memory.ZeroMem.APIKey)
	require.Empty(t, cfg.Embedding.APIKey)
	require.Equal(t, "fixture-key", os.Getenv("OPENAI_API_KEY"))
	require.Equal(t, filepath.Join(local, "projects"), cfg.Workdir)
	require.Equal(t, filepath.Join(local, "config.yaml"), cfg.ConfigPath)
	require.Equal(t, cfg.ConfigPath, findConfigYAMLPath())
	require.Equal(t, filepath.Join(local, "credentials.json"), config.DefaultCredentialsPath())
	require.Equal(t, local, filepath.Dir(config.DefaultSecretsKeyPath()))
	path, err := DatabasePath()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(local, "manifold.db"), path)
	require.NoFileExists(t, path)
	t.Setenv(secrets.EnvKeyName, "unrelated-invalid-key")
	store, err := credentials.NewFileStore(config.DefaultCredentialsPath(), config.DefaultSecretsKeyPath())
	require.NoError(t, err)
	require.NoError(t, store.Save("openai", "synthetic-provider-key"))
	require.FileExists(t, config.DefaultSecretsKeyPath())
	require.Equal(t, "unrelated-invalid-key", os.Getenv(secrets.EnvKeyName))
	t.Setenv(secrets.EnvKeyName, "")
	got, found, err := store.Load("openai")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "synthetic-provider-key", got)
	require.Empty(t, os.Getenv(secrets.EnvKeyName))
	require.NoFileExists(t, filepath.Join(root, "secret.key"))
	require.NoFileExists(t, filepath.Join(root, "credentials.json"))
	a, _, stop, err := initializeServerApp(t.Context(), ServerOptions{SingleUser: true, LoopbackOnly: true, RandomPort: true, PrimaryCredentialStore: store})
	require.NoError(t, err)
	a.close()
	require.NoError(t, stop(t.Context()))
	require.FileExists(t, path)
	require.NoFileExists(t, filepath.Join(root, "manifold.db"))
	require.Empty(t, os.Getenv(secrets.EnvKeyName))
	require.NoError(t, os.WriteFile(config.DefaultSecretsKeyPath(), nil, 0600))
	require.Error(t, store.Save("openai", "replacement"))
	info, err := os.Stat(config.DefaultSecretsKeyPath())
	require.NoError(t, err)
	require.Zero(t, info.Size())
}

func TestDesktopLaunchInputs(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(cwd)
	root := filepath.Join(home, ".manifold")
	lock, err := profile.Claim(t.Context(), filepath.Join(root, "run"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, lock.Release()) })
	require.NoError(t, lock.ActivateDesktop())
	t.Setenv(config.EnvConfigPath, filepath.Join(cwd, "config.yaml"))
	t.Setenv("SPECIALISTS_CONFIG", filepath.Join(cwd, "config.yaml"))
	t.Setenv("OPENAI_API_KEY", "fixture")
	t.Setenv(config.SandboxModeEnvVar, "invalid")
	for _, dir := range []string{root, cwd} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY=decoy"), 0600))
	}
	require.NoError(t, os.WriteFile("config.yaml", []byte("invalid: ["), 0600))
	require.NoError(t, loadEnv())
	require.Equal(t, "fixture", os.Getenv("OPENAI_API_KEY"))
	cfg, err := config.Load()
	require.NoError(t, err)
	require.Empty(t, cfg.LLMClient.OpenAI.APIKey)
	require.False(t, cfg.Browser.ChromeExplicitlyDisabled)
	require.Equal(t, filepath.Join(root, "config.yaml"), cfg.ConfigPath)
	legacy := filepath.Join(root, "config.yml")
	data := []byte("# Example only: ${SECRET}\nbrowser:\n  enabled: false\n  chrome:\n    origins: [https://docs.example.org]\n")
	require.NoError(t, os.WriteFile(legacy, data, 0600))
	cfg, err = config.Load()
	require.NoError(t, err)
	require.Equal(t, legacy, findConfigYAMLPath())
	require.Equal(t, sha256.Sum256(data), cfg.ConfigDigest)
	require.True(t, cfg.Browser.ChromeExplicitlyDisabled)
	require.Equal(t, []string{"https://docs.example.org"}, cfg.Browser.Chrome.Origins)
	b, err := os.ReadFile(legacy)
	require.NoError(t, err)
	require.Equal(t, data, b)
	require.NoError(t, os.WriteFile(legacy, []byte("browser:\n  enabled: ${OPENAI_API_KEY}"), 0600))
	_, err = config.Load()
	require.Error(t, err)
	require.NotContains(t, err.Error(), "fixture")
	for _, input := range []string{
		"workdir: .",
		"databases: {sqlite: {path: attack.db}}",
		"auth: {enabled: true}",
		`llm_client: {openai: {apiKey: "\u0024{OPENAI_API_KEY}"}}`,
		"llm_client: {openai: {apiKey: [fixture]}}",
	} {
		require.NoError(t, os.WriteFile(legacy, []byte(input), 0600))
		_, err = config.Load()
		require.Error(t, err, input)
		require.NotContains(t, err.Error(), "fixture")
	}
	t.Setenv(secrets.EnvKeyName, "ignored")
	_, err = secrets.EnsurePersistentKey(config.DefaultSecretsKeyPath())
	require.NoError(t, err)
	require.FileExists(t, config.DefaultSecretsKeyPath())
	_, err = secrets.NewStorageCodec()
	require.NoError(t, err)
	require.Equal(t, "ignored", os.Getenv(secrets.EnvKeyName))
}
