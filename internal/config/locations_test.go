package config

import (
	"manifold/internal/profile"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDesktopStorageSelection(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	claim := func() *profile.Lock {
		l, err := profile.Claim(t.Context(), filepath.Join(root, "run"))
		require.NoError(t, err)
		require.NoError(t, l.ActivateDesktop())
		t.Cleanup(func() { require.NoError(t, l.Release()) })
		return l
	}
	l := claim()
	loc := profile.Locations{Database: "restored-15530e87-6aba-4284-9973-17a20873fe2d.db", Workdir: t.TempDir()}
	path := filepath.Join(root, loc.Database)
	require.NoError(t, os.WriteFile(path, []byte("copy"), 0600))
	require.NoError(t, profile.Schedule(profile.Locations{}, loc))
	require.NoError(t, l.Release())
	claim()
	cfg, err := Load()
	require.NoError(t, err)
	require.Zero(t, cfg.ImageTool)
	cfg.LLMClient = LLMClientConfig{Provider: "openai", OpenAI: OpenAIConfig{BaseURL: "https://primary.example/v1", APIKey: "primary", ExtraHeaders: map[string]string{"Private": "secret"}, ExtraParams: map[string]any{"private": "param"}}}
	cfg.Summary.LLMClient = LLMClientConfig{Provider: "openai", OpenAI: OpenAIConfig{BaseURL: "https://summary.example/v1"}}
	applySummaryDefaults(&cfg)
	require.Empty(t, cfg.Summary.LLMClient.ActiveAPIKey())
	require.Empty(t, cfg.Summary.LLMClient.OpenAI.ExtraHeaders)
	require.Empty(t, cfg.Summary.LLMClient.OpenAI.ExtraParams)
	cfg.Summary.LLMClient = LLMClientConfig{}
	cfg.LLMClient.OpenAI.SummaryBaseURL = ""
	applySummaryDefaults(&cfg)
	require.Equal(t, "primary", cfg.Summary.LLMClient.ActiveAPIKey())
	require.Equal(t, path, cfg.Databases.SQLite.Path)
	require.Equal(t, loc.Workdir, cfg.Workdir)
	original, err := ConfiguredDatabase()
	require.NoError(t, err)
	require.Empty(t, original)
	require.NoError(t, os.Rename(path, path+".moved"))
	_, err = Load()
	require.Error(t, err)
	require.NoFileExists(t, path)
}

func TestDesktopRefusesSharedAccountProfiles(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		refused    bool
	}{
		{name: "accounts on", yaml: "auth:\n  enabled: true\n  clientSecret: fixture-auth-secret\n", refused: true},
		{name: "accounts off", yaml: "auth:\n  enabled: false\n"},
		{name: "no auth group", yaml: "maxSteps: 3\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("HOME", root)
			t.Setenv("USERPROFILE", root)
			l, err := profile.Claim(t.Context(), filepath.Join(root, "run"))
			require.NoError(t, err)
			require.NoError(t, l.ActivateDesktop())
			t.Cleanup(func() { require.NoError(t, l.Release()) })
			path := DefaultConfigPath()
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0o600))
			cfg, err := Load()
			if tc.refused {
				require.ErrorContains(t, err, "shared accounts")
				return
			}
			require.NoError(t, err)
			require.False(t, cfg.SharedAccounts)
		})
	}
}
