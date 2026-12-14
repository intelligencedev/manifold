package agentd

import (
	"context"
	"encoding/json"
	appcodeqa "manifold/internal/codeqa"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/commandexec"
	"manifold/internal/config"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestSettingsCannotTransitionSandboxMode(t *testing.T) {
	t.Parallel()
	for _, running := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		for _, requested := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
			a, path := newPartialSaveApp(t)
			a.cfg.Exec.Sandbox.Mode = running
			a.cfg.Exec.Sandbox.Enabled = running.LegacyEnabled()
			raw, err := json.Marshal(map[string]any{"sandboxMode": requested})
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			a.handleUpdateAgentdConfig(rec, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(string(raw))))
			if requested == running {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			} else {
				require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "restart")
			}
			require.Equal(t, running, a.cfg.Exec.Sandbox.EffectiveMode())
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var disk config.Config
			require.NoError(t, yaml.Unmarshal(data, &disk))
			require.Empty(t, disk.Exec.Sandbox.Mode)
			require.Nil(t, disk.Exec.Sandbox.Enabled)
		}
	}
}

func TestLegacySettingsCannotChangeSandboxMode(t *testing.T) {
	t.Parallel()
	a, _ := newPartialSaveApp(t)
	rec := httptest.NewRecorder()
	a.handleUpdateAgentdConfig(rec, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(`{"sandboxEnabled":false}`)))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Equal(t, config.SandboxModeEnforced, a.cfg.Exec.Sandbox.EffectiveMode())
}

func TestSandboxNextStartConfigDoesNotChangeRuntime(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv(config.SandboxModeEnvVar, "")
	path := filepath.Join(dir, "config.yaml")
	t.Setenv(config.EnvConfigPath, path)
	require.NoError(t, os.WriteFile(path, []byte("workdir: .\nexec:\n  sandbox:\n    mode: enforced\n"), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	a := &app{cfg: &cfg}
	for _, body := range []string{
		`{"configPatch":{"exec":{"sandbox":{"mode":"off"}}}}`,
		`{"configSource":"workdir: .\nexec:\n  sandbox:\n    mode: off\n"}`,
	} {
		rec := httptest.NewRecorder()
		a.handleUpdateAgentdConfig(rec, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body)))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, "true", rec.Header().Get("X-Needs-Restart"))
		var settings struct {
			SandboxMode          string `json:"sandboxMode"`
			SandboxModeEffective string `json:"sandboxModeEffective"`
			SandboxModePending   string `json:"sandboxModePending"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &settings))
		require.Equal(t, "enforced", settings.SandboxMode)
		require.Equal(t, "enforced", settings.SandboxModeEffective)
		require.Equal(t, "off", settings.SandboxModePending)
		require.Equal(t, config.SandboxModeEnforced, a.cfg.Exec.Sandbox.EffectiveMode())
	}
	require.Equal(t, "off", a.currentAgentdSettings().SandboxModePending)
	putAgentdSettings(t, a, `{"logLevel":"warn"}`)
	require.Equal(t, config.SandboxModeEnforced, a.cfg.Exec.Sandbox.EffectiveMode())
	saved, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, config.SandboxModeOff, saved.Exec.Sandbox.EffectiveMode())
}

// A focused settings save may request a different *next-start* mode through
// sandboxModePending (Settings > Timeouts & Safety). It is persisted to
// exec.sandbox.mode in config.yaml and applies on the next launch; the running
// process keeps its launch-resolved mode.
func TestFocusedSettingsPersistNextStartSandboxMode(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv(config.SandboxModeEnvVar, "")
	path := filepath.Join(dir, "config.yaml")
	t.Setenv(config.EnvConfigPath, path)
	require.NoError(t, os.WriteFile(path, []byte("workdir: .\nlogLevel: info\n"), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	a := &app{cfg: &cfg}

	putAgentdSettings(t, a, `{"sandboxModePending":"off","logLevel":"warn"}`)

	// The running process keeps its launch-resolved mode.
	require.Equal(t, config.SandboxModeEnforced, a.cfg.Exec.Sandbox.EffectiveMode())

	rec := httptest.NewRecorder()
	a.handleGetAgentdConfig(rec, httptest.NewRequest(http.MethodGet, "/api/config/agentd", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var settings struct {
		SandboxMode        string `json:"sandboxMode"`
		SandboxModePending string `json:"sandboxModePending"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &settings))
	require.Equal(t, "enforced", settings.SandboxMode)
	require.Equal(t, "off", settings.SandboxModePending)

	saved, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, config.SandboxModeOff, saved.Exec.Sandbox.EffectiveMode())
}

// An invalid next-start mode is rejected before anything is persisted.
func TestFocusedSettingsRejectInvalidNextStartSandboxMode(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv(config.SandboxModeEnvVar, "")
	path := filepath.Join(dir, "config.yaml")
	t.Setenv(config.EnvConfigPath, path)
	require.NoError(t, os.WriteFile(path, []byte("workdir: .\n"), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	a := &app{cfg: &cfg}

	rec := httptest.NewRecorder()
	a.handleUpdateAgentdConfig(rec, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(`{"sandboxModePending":"bogus"}`)))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "sandboxModePending")

	saved, err := config.Load()
	require.NoError(t, err)
	// Nothing was persisted: the file keeps the enforced default.
	require.Equal(t, config.SandboxModeEnforced, saved.Exec.Sandbox.EffectiveMode())
	require.Equal(t, config.SandboxModeEnforced, a.cfg.Exec.Sandbox.EffectiveMode())
}

func TestSandboxSettingsPersistEveryModeWithoutChangingLaunchResolution(t *testing.T) {
	for _, running := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		for _, requested := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
			t.Run(string(running)+" to "+string(requested), func(t *testing.T) {
				a, path := newPartialSaveApp(t)
				a.cfg.Exec.Sandbox.Mode = running
				a.cfg.Exec.Sandbox.Enabled = running.LegacyEnabled()
				a.cfg.Exec.Sandbox.Resolution = config.SandboxResolution{Mode: running, Source: config.SandboxSourceFlag}
				a.cfg.Exec.Sandbox.Network.AllowedDomains = []string{"example.com"}
				// A contradictory deprecated alias is canonicalized on disk by
				// the explicit next-launch choice; it never selects off itself.
				require.NoError(t, os.WriteFile(path, []byte("exec:\n  sandbox:\n    enabled: true\n    network:\n      allowedDomains: [example.com]\n"), 0600))
				// Explicit running-mode echoes win over the lossy legacy echo.
				body, err := json.Marshal(map[string]any{"sandboxModePending": requested, "sandboxMode": running, "sandboxEnabled": !*running.LegacyEnabled()})
				require.NoError(t, err)
				rec := httptest.NewRecorder()
				a.handleUpdateAgentdConfig(rec, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(string(body))))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, "true", rec.Header().Get("X-Needs-Restart"))
				require.Equal(t, running, a.cfg.Exec.Sandbox.EffectiveMode())
				require.Equal(t, config.SandboxSourceFlag, a.cfg.Exec.Sandbox.Resolution.Source)
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				var saved config.Config
				require.NoError(t, yaml.Unmarshal(data, &saved))
				require.Equal(t, requested, saved.Exec.Sandbox.Mode)
				require.Equal(t, requested.LegacyEnabled(), saved.Exec.Sandbox.Enabled)
				require.Equal(t, []string{"example.com"}, saved.Exec.Sandbox.Network.AllowedDomains)
				if requested != config.SandboxModeEnforced {
					saved.Exec.CommandRules = []config.ExecCommandRule{{Decision: "allow", Pattern: []string{"echo"}}}
					_, err := commandexec.Prepare(context.Background(), saved.Exec, commandexec.PrepareRequest{Command: "echo", Workdir: t.TempDir(), Context: commandexec.ContextCLI})
					require.ErrorContains(t, err, "allowedDomains requires exec.sandbox.mode=enforced")
				}
			})
		}
	}
}

func TestInvalidPendingSandboxModeCannotPartiallyPersistConfigPatch(t *testing.T) {
	t.Parallel()
	for _, invalid := range []string{`"bogus"`, `""`, `"  "`, `null`, `false`, `42`} {
		a, path := newPartialSaveApp(t)
		before, err := os.ReadFile(path)
		require.NoError(t, err)
		body := `{"sandboxModePending":` + invalid + `,"configPatch":{"exec":{"sandbox":{"mode":"off"}}}}`
		rec := httptest.NewRecorder()
		a.handleUpdateAgentdConfig(rec, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.Equal(t, config.SandboxModeEnforced, a.cfg.Exec.Sandbox.EffectiveMode())
	}
}

func TestSandboxSettingsKeepLaunchPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv(config.EnvConfigPath, filepath.Join(dir, "config.yaml"))
	t.Setenv(config.SandboxModeEnvVar, "permissive")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("workdir: .\nexec:\n  sandbox:\n    mode: enforced\n"), 0600))
	cfg, err := config.LoadWithSandboxMode("off")
	require.NoError(t, err)
	a := &app{cfg: &cfg}
	putAgentdSettings(t, a, `{"sandboxModePending":"enforced"}`)
	require.Equal(t, config.SandboxModeOff, cfg.Exec.Sandbox.EffectiveMode())
	require.Equal(t, "enforced", a.currentAgentdSettings().SandboxModePending)
	// A fresh launch retains flag > environment > the saved preference.
	flagged, err := config.LoadWithSandboxMode("off")
	require.NoError(t, err)
	require.Equal(t, config.SandboxModeOff, flagged.Exec.Sandbox.EffectiveMode())
	environment, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, config.SandboxModePermissive, environment.Exec.Sandbox.EffectiveMode())
	t.Setenv(config.SandboxModeEnvVar, "")
	saved, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, config.SandboxModeEnforced, saved.Exec.Sandbox.EffectiveMode())
}

func TestCodeQAHTTPRepositoryPathHonorsLaunchMode(t *testing.T) {
	t.Parallel()
	base, outside := t.TempDir(), t.TempDir()
	a := &app{cfg: &config.Config{Workdir: base}}
	a.cfg.Exec.Sandbox.Mode = config.SandboxModeOff
	path, err := a.resolveCodeQARepositoryPath(context.Background(), 0, &appcodeqa.RunRequest{RepositoryPath: outside})
	require.NoError(t, err)
	require.Equal(t, outside, path)
	a.cfg.Exec.Sandbox.Mode = config.SandboxModePermissive
	_, err = a.resolveCodeQARepositoryPath(context.Background(), 0, &appcodeqa.RunRequest{RepositoryPath: outside})
	require.Error(t, err)
}

func TestSandboxLaunchOptions(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"enforced", "permissive", "off"} {
		opts, err := parseLaunchOptions([]string{"--sandbox=" + raw})
		require.NoError(t, err)
		require.Equal(t, raw, opts.SandboxMode)
	}
	opts, err := parseLaunchOptions(nil)
	require.NoError(t, err)
	require.Empty(t, opts.SandboxMode)
	_, err = parseLaunchOptions([]string{"--sandbox=invalid"})
	require.Error(t, err)
	_, err = parseLaunchOptions([]string{"unexpected"})
	require.Error(t, err)
}

func TestPromptEditorUsesRunningModeAcrossSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(config.EnvConfigPath, path)
	require.NoError(t, os.WriteFile(path, []byte("workdir: .\nexec:\n  sandbox:\n    mode: enforced\n"), 0600))
	cfg, err := config.LoadWithSandboxMode("off")
	require.NoError(t, err)
	a := &app{cfg: &cfg}
	for _, view := range []agentdSettings{a.currentAgentdSettings(), a.persistedAgentdSettings()} {
		require.Contains(t, view.PromptDefaults.BaseSystem, "path confinement is disabled")
		require.NotContains(t, view.PromptDefaults.BaseSystem, "never use an absolute path")
	}
	editor := a.currentAgentdSettings().PromptDefaults.BaseSystem
	for _, value := range []string{editor + "\nKeep release IDs.", editor} {
		body, err := json.Marshal(map[string]string{"promptBaseSystem": value})
		require.NoError(t, err)
		putAgentdSettings(t, a, string(body))
		stored, err := config.LoadWithSandboxMode("enforced")
		require.NoError(t, err)
		require.Equal(t, cfg.PromptOverrides.BaseSystem, stored.PromptOverrides.BaseSystem)
		if value == editor {
			require.Empty(t, stored.PromptOverrides.BaseSystem)
			continue
		}
		require.Equal(t, value, a.currentAgentdSettings().PromptBaseSystem)
		next := currentAgentdSettings(&stored)
		require.Contains(t, next.PromptBaseSystem, "never use an absolute path")
		require.Contains(t, next.PromptBaseSystem, "Keep release IDs.")
		require.NotContains(t, next.PromptBaseSystem, "path confinement is disabled")
	}
}
