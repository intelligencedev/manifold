package agentd

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/secrets"
)

func TestLegacyPreferenceImport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, ".manifold")
	require.NoError(t, os.Mkdir(root, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="), 0600))
	file := filepath.Join(root, "config.yaml")
	const fixture = "browser: {enabled: false, chrome: {origins: [https://docs.example.org]}}\nmaxSteps: 9\nmodels: {contextWindows: {example: 50000}}\nlexMinify: {enabled: true, level: 3}\nagentRunTimeoutSeconds: 65\nunknown: synthetic-private\n"
	require.NoError(t, os.WriteFile(file, []byte(fixture), 0600))
	cfg := config.Config{ConfigPath: file, ConfigDigest: sha256.Sum256([]byte(fixture)), MaxSteps: 9, MaxToolParallelism: 3, LogLevel: "warn"}
	cfg.Browser.ChromeExplicitlyDisabled = true
	cfg.Browser.Chrome.Origins = []string{"https://docs.example.org"}
	cfg.Exec.Sandbox.Resolution = config.SandboxResolution{Mode: config.SandboxMode("enforced"), Source: config.SandboxSourceConfig}
	d := &desktopSettings{dir: root, write: writeSettingsFile}
	opts := ServerOptions{SingleUser: true, LoopbackOnly: true, DefaultDesktopChrome: true, AccessToken: "test-only-token"}
	applyDesktopDefaults(&cfg, opts)
	d.prepareImport(&cfg)
	a := &app{cfg: &cfg, singleUser: true, desktopSettings: d}
	h := desktopauth.Middleware(opts.AccessToken, http.HandlerFunc(a.importPreferences))
	call := func(method, body, token string, status int) importStatus {
		t.Helper()
		req := httptest.NewRequest(method, "/api/settings/import", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		for _, s := range []string{file, "docs.example.org", "synthetic-private", "secret.key", opts.AccessToken} {
			require.NotContains(t, w.Body.String(), s)
		}
		var out importStatus
		if status == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		}
		return out
	}
	call("GET", "", "", 401)
	status := call("GET", "", opts.AccessToken, 200)
	require.True(t, status.Budgets)
	require.True(t, status.Available)
	require.NotEmpty(t, status.Ticket)
	require.Equal(t, 1, status.Sites)
	require.False(t, status.Chrome)
	require.Equal(t, 9, status.MaxSteps)
	require.Equal(t, "warn", status.LogLevel)
	require.Equal(t, new(3), status.MaxToolParallelism)
	require.NoFileExists(t, filepath.Join(root, settingsName))
	body := `{"revision":0,"ticket":"` + status.Ticket + `"}`
	call("POST", strings.Replace(body, "0,", "1,", 1), opts.AccessToken, 409)
	call("POST", strings.Replace(body, status.Ticket, "another", 1), opts.AccessToken, 409)
	call("POST", strings.Replace(body, "}", `,"path":"other"}`, 1), opts.AccessToken, 400)
	require.NoError(t, os.WriteFile(file, []byte(fixture+"# changed"), 0600))
	call("POST", body, opts.AccessToken, 409)
	require.NoFileExists(t, filepath.Join(root, settingsName))
	require.NoError(t, os.WriteFile(file, []byte(fixture), 0600))
	result := call("POST", body, opts.AccessToken, 200)
	require.True(t, result.Imported)
	require.Equal(t, uint64(1), result.Revision)
	require.Equal(t, result, call("POST", body, opts.AccessToken, 200))
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, fixture, string(b))
	raw, err := os.ReadFile(filepath.Join(root, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "synthetic-private")
	restart := &desktopSettings{dir: root, write: writeSettingsFile}
	next := &config.Config{}
	require.NoError(t, restart.restore(next))
	restart.applyChrome(next, opts)
	require.Equal(t, 9, next.MaxSteps)
	require.Equal(t, 50000, next.Models.ContextWindows["example"])
	require.Equal(t, 65, next.AgentRunTimeoutSeconds)
	require.True(t, next.LexMinify.Enabled)
	require.Equal(t, 3, next.LexMinify.Level)
	require.Equal(t, 3, next.MaxToolParallelism)
	require.Equal(t, "warn", next.LogLevel)
	require.False(t, next.Browser.AllowsRoute("chrome"))
	require.Equal(t, cfg.Browser.Chrome.Origins, next.Browser.Chrome.Origins)
	codec, err := secrets.ProfileCodec()
	require.NoError(t, err)
	plain, err := codec.OpenString(restart.current.LegacySnapshot, legacyAAD)
	require.NoError(t, err)
	require.Equal(t, fixture, plain)
	// A malformed protected copy must not masquerade as a completed import.
	for _, invalid := range []string{"", "unsealed", restart.current.LegacySnapshot + "!"} {
		doc := restart.current
		doc.LegacySnapshot = invalid
		require.NoError(t, restart.save(settingsName, doc))
		require.ErrorIs(t, restart.restore(&config.Config{}), errSetupInvalid)
	}
	require.ErrorIs(t, d.save(settingsName, strings.Repeat("x", 1<<20)), errSetupInvalid)
}

func TestImportDoesNotOverwriteDesktopChanges(t *testing.T) {
	d, _ := profileFixture(t)
	cfg := &config.Config{ConfigPath: filepath.Join(d.dir, "config.yml"), ConfigDigest: sha256.Sum256([]byte("maxSteps: 3"))}
	require.NoError(t, os.WriteFile(cfg.ConfigPath, []byte("maxSteps: 3"), 0600))
	cfg.Browser.DesktopChrome = true
	cfg.Exec.Sandbox.Resolution = config.SandboxResolution{Mode: config.SandboxMode("off"), Source: config.SandboxSourceFlag}
	d.prepareImport(cfg)
	require.Nil(t, d.legacy)
	cfg.Exec.Sandbox.Resolution.Source = config.SandboxSourceConfig
	d.current.Chrome = &chromePreferences{Enabled: false}
	d.current.Execution = executionPreferences{MaxSteps: 5, Sandbox: "enforced"}
	d.prepareImport(cfg)
	require.NotNil(t, d.legacy)
	require.False(t, d.legacy.chrome.Enabled)
	require.Equal(t, d.current.Execution, d.legacy.execution)
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.yml")
	d.prepareImport(cfg)
	require.Nil(t, d.legacy)
}
