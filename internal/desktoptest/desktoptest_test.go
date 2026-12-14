package desktoptest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

const helperEnv = "DESKTOPTEST_HELPER"

// TestMain runs Prepare in a process of its own because it replaces the
// environment and working directory.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "" {
		os.Exit(m.Run())
	}
	if err := Prepare(); err != nil {
		_, _ = os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	_, _ = os.Stdout.WriteString(strings.Join(append(os.Environ(), "cwd="+dir), "\n"))
}

// prepare returns the helper's output, or what it reported when it failed.
func prepare(t *testing.T, env ...string) (string, error) {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(executable)
	cmd.Env = append(env, helperEnv+"=1")
	output, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return string(exit.Stderr), err
	}
	return string(output), err
}

func newRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", RootPrefix)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(root)) })
	return root
}

func TestPrepareIsolatesTheProcess(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "ambient-key")
	t.Setenv("MANIFOLD_CONFIG", "/ambient/config.yaml")
	root := newRoot(t)
	env := append(Environ(FirstRun, root, ""), "OPENAI_API_KEY=ambient-key", "MANIFOLD_CONFIG=/ambient/config.yaml")

	output, err := prepare(t, env...)

	require.NoError(t, err, output)
	assert.Contains(t, output, "HOME="+Home(root)+"\n")
	assert.Contains(t, output, "USERPROFILE="+Home(root)+"\n")
	assert.NotContains(t, output, "ambient")
	assert.NotContains(t, output, "MANIFOLD_")
	work, err := filepath.EvalSymlinks(filepath.Join(Home(root), "work"))
	require.NoError(t, err)
	assert.Contains(t, output, "cwd=")
	_, cwd, _ := strings.Cut(output, "cwd=")
	resolved, err := filepath.EvalSymlinks(cwd)
	require.NoError(t, err)
	assert.Equal(t, work, resolved)
	assert.NoFileExists(t, filepath.Join(Home(root), ".manifold", "config.yaml"))
}

func TestPrepareSeedsChatOnce(t *testing.T) {
	root := newRoot(t)
	env := Environ(Chat, root, "http://127.0.0.1:4321/v1")
	path := filepath.Join(Home(root), ".manifold", "config.yaml")

	output, err := prepare(t, env...)
	require.NoError(t, err, output)

	t.Setenv("HOME", Home(root))
	t.Setenv("USERPROFILE", Home(root))
	t.Setenv(config.EnvConfigPath, path)
	t.Chdir(filepath.Join(Home(root), "work"))
	loaded, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, "local", loaded.LLMClient.Provider)
	assert.Equal(t, "http://127.0.0.1:4321/v1", loaded.LLMClient.OpenAI.BaseURL)
	assert.Equal(t, Model, loaded.LLMClient.OpenAI.Model)

	require.NoError(t, os.WriteFile(path, []byte("saved by the app"), 0o600))
	output, err = prepare(t, env...)
	require.NoError(t, err, output)
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "saved by the app", string(saved), "a relaunch must keep the app's own state")
	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".seed-*"))
	require.NoError(t, err)
	assert.Empty(t, leftovers)
}

func TestPrepareRejects(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	root := newRoot(t)
	nested := filepath.Join(root, RootPrefix+"nested")
	require.NoError(t, os.Mkdir(nested, 0o700))
	escape := filepath.Join(filepath.Dir(root), RootPrefix+"link-"+filepath.Base(root))
	if err := os.Symlink(home, escape); err == nil {
		t.Cleanup(func() { assert.NoError(t, os.Remove(escape)) })
	}

	tests := []struct {
		name, scenario, root, provider, want string
	}{
		{"no scenario", "", root, "", ScenarioEnv},
		{"unknown scenario", "rm -rf", root, "", ScenarioEnv},
		{"no root", FirstRun, "", "", RootEnv},
		{"real home", FirstRun, home, "", RootEnv},
		{"missing root", FirstRun, root + "-gone", "", RootEnv},
		{"temporary directory itself", FirstRun, os.TempDir(), "", RootEnv},
		{"nested root", FirstRun, nested, "", RootEnv},
		{"link to the real home", FirstRun, escape, "", RootEnv},
		{"no provider", Chat, root, "", ProviderEnv},
		{"remote provider", Chat, root, "http://192.0.2.1/v1", ProviderEnv},
		{"hostname provider", Chat, root, "http://localhost:1/v1", ProviderEnv},
		{"malformed provider", Chat, root, "http://[::1", ProviderEnv},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output, err := prepare(t, Environ(test.scenario, test.root, test.provider)...)
			require.Error(t, err)
			assert.Contains(t, output, test.want)
			assert.NoDirExists(t, Home(root), "a rejected launch must not write")
		})
	}
}

func TestPrepareRequiresTheCoreFoundationHome(t *testing.T) {
	root := newRoot(t)
	env := append(Environ(FirstRun, root, ""), coreFoundationHomeEnv+"=")
	output, err := prepare(t, env...)
	if filepath.Separator != '/' || !strings.Contains(output, coreFoundationHomeEnv+" must be") {
		require.NoError(t, err, "only macOS has a Core Foundation home: %s", output)
		return
	}
	require.Error(t, err)
	assert.NoDirExists(t, Home(root))
}

func TestPrepareHome(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "synthetic")
	t.Setenv("MANIFOLD_TEST_PROVIDER", "fixture")
	home := t.TempDir()
	env, err := PrepareHome(home)
	require.NoError(t, err)
	require.Equal(t, home, env["CFFIXED_USER_HOME"])
	for _, key := range []string{"APPDATA", "LOCALAPPDATA", "WEBVIEW2_USER_DATA_FOLDER"} {
		rel, err := filepath.Rel(home, env[key])
		require.NoError(t, err)
		require.True(t, filepath.IsLocal(rel))
	}
	require.NotContains(t, env, "OPENAI_API_KEY")
	require.NotContains(t, env, ProviderEnv)
	require.DirExists(t, filepath.Join(home, "work"))
	_, err = PrepareHome("relative")
	require.Error(t, err)
}
