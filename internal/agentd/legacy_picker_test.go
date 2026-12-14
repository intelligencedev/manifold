package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/desktopauth"

	"github.com/stretchr/testify/require"
)

func TestPickEarlierDesktopSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	require.NoError(t, os.Mkdir(filepath.Join(home, ".manifold"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".manifold", "secret.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="), 0600))
	d, _ := profileFixture(t)
	cfg := &config.Config{MaxSteps: 10}
	cfg.Exec.Sandbox.Resolution.Mode = config.SandboxModeEnforced
	cfg.Browser.DesktopChrome = true
	cfg.Browser.Chrome.Origins = []string{"https://docs.example.org"}
	file := filepath.Join(t.TempDir(), "backup.yml")
	calls := 0
	a := &app{desktopSettings: d, singleUser: true}
	d.chooseLegacy = func() (string, error) {
		require.True(t, a.settingsMu.TryLock(), "never block the profile while the system dialog is open")
		a.settingsMu.Unlock()
		calls++
		return file, nil
	}
	d.prepareImport(cfg)
	h := desktopauth.Middleware("test", http.HandlerFunc(a.importPreferences))
	call := func(body string, code int) importStatus {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/settings/import", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, code, w.Code, w.Body.String())
		for _, secret := range []string{"backup.yml", "synthetic-private", "docs.example.org", file} {
			if secret != "" {
				require.NotContains(t, w.Body.String(), secret)
			}
		}
		var result importStatus
		if code == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		}
		return result
	}
	const choose = `{"revision":0,"choose":true}`
	call(`{"revision":0,"choose":true,"path":"ignored"}`, 400)
	call(`{"revision":0,"choose":true,"ticket":"conflict"}`, 400)
	call(`{"revision":1,"choose":true}`, 409)
	require.Zero(t, calls)
	for _, invalid := range []string{
		"maxSteps: -1", "maxSteps: 9\nauth: {enabled: true}", "maxSteps: 9\ndatabases: {backend: postgres}",
		"maxSteps: 9\n---\nmaxSteps: 2", "maxSteps: 1\nmaxSteps: 2", "unknown: synthetic-private",
		"logLevel: ${LEVEL}", "browser: {chrome: {origins: [file:///]}}", "maxSteps: 5\nexec: {sandbox: {mode: broken}}",
		strings.Repeat("x", 256<<10+1),
	} {
		require.NoError(t, os.WriteFile(file, []byte(invalid), 0600))
		call(choose, 400)
		require.Nil(t, d.legacy)
	}
	const raw = "maxSteps: 8\nmaxToolParallelism: 2\nlogLevel: warn\nexec: {sandbox: {mode: off}}\nbrowser: {chrome: {origins: [https://docs.example.org, https://other.example.org]}}\nextra: synthetic-private\n"
	require.NoError(t, os.WriteFile(file, []byte(raw), 0600))
	first := call(choose, 200)
	require.True(t, first.Available)
	require.True(t, first.Chrome)
	require.False(t, first.Drafts)
	require.Equal(t, 1, first.Sites)
	require.Equal(t, 8, first.MaxSteps)
	require.Equal(t, new(2), first.MaxToolParallelism)
	require.Equal(t, "enforced", first.Sandbox)
	require.Equal(t, "warn", first.LogLevel)
	require.NoFileExists(t, filepath.Join(d.dir, settingsName))
	selected := file
	file = ""
	require.Equal(t, first, call(choose, 200))
	file = selected
	save := func(ticket string) string { return `{"revision":0,"ticket":"` + ticket + `"}` }
	require.NoError(t, os.WriteFile(file, []byte("browser: {enabled: false}"), 0600))
	call(save(first.Ticket), 409)
	second := call(choose, 200)
	require.False(t, second.Chrome)
	require.Equal(t, 10, second.MaxSteps)
	call(save(first.Ticket), 409)
	require.True(t, call(save(second.Ticket), 200).Imported)
	require.False(t, d.current.Chrome.Enabled)
	require.Equal(t, 10, d.current.Execution.MaxSteps)
	call(`{"revision":1,"choose":true}`, 409)
}

func TestRejectSelectionChangedWhileDialogOpen(t *testing.T) {
	d, _ := profileFixture(t)
	a := &app{desktopSettings: d, singleUser: true}
	d.chooseLegacy = func() (string, error) { d.current.Revision++; return "", nil }
	d.prepareImport(&config.Config{})
	require.ErrorIs(t, a.pickLegacy(t.Context(), 0), errStaleRevision)
}

func TestSelectedSettingsRespectBoundaries(t *testing.T) {
	t.Parallel()
	base := legacyPreferences{
		chrome:    chromePreferences{Enabled: true, Restricted: true, Origins: []string{"https://a.example.org"}},
		execution: executionPreferences{MaxSteps: 7, Sandbox: "enforced"},
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "old.yaml")
	for _, data := range []string{"browser: {chrome: {origins: [https://b.example.org]}}", "browser: {chrome: {origins: [https://a.example.org, https://a.example.org]}}", "maxToolParallelism: -1"} {
		require.NoError(t, os.WriteFile(file, []byte(data), 0600))
		_, err := previewLegacy(file, base)
		require.ErrorIs(t, err, errSetupInvalid)
	}
	require.NoError(t, os.WriteFile(file, []byte("maxSteps: 4"), 0600))
	for _, name := range []string{dir, filepath.Base(file), filepath.Join(dir, "old.json")} {
		_, err := readLegacy(name)
		require.ErrorIs(t, err, errSetupInvalid)
	}
	link := filepath.Join(dir, "link.yml")
	if os.Symlink(file, link) == nil {
		_, err := readLegacy(link)
		require.ErrorIs(t, err, errSetupInvalid)
	}
}

func TestPickRuntimePreferences(t *testing.T) {
	base := legacyPreferences{execution: executionPreferences{MaxSteps: 5, Sandbox: "enforced"}}
	path := filepath.Join(t.TempDir(), "settings.yml")
	for _, v := range []string{"models: {contextWindows: {sample: -1}}", "lexMinify: {level: 420}", "streamRunTimeoutSeconds: -1", "maxSteps: 1\nmodels: {defaultContextWindowTokens: -1}"} {
		require.NoError(t, os.WriteFile(path, []byte(v), 0600))
		_, err := previewLegacy(path, base)
		require.ErrorIs(t, err, errSetupInvalid)
	}
	require.NoError(t, os.WriteFile(path, []byte("models: {defaultContextWindowTokens: 64000}\nstreamRunTimeoutSeconds: 90\n"), 0600))
	_, err := previewLegacy(path, base)
	require.NoError(t, err)
}

func TestImportedBudgetsRespectCurrentEdits(t *testing.T) {
	doc := settingsDocument{Tuning: &launchTuning{AgentRunTimeoutSeconds: new(0), LexMinifyEnabled: new(false)}}
	doc.Runtime.Models = &config.ModelsConfig{DefaultContextWindowTokens: 40}
	before := doc.Tuning
	var limits legacyLimits
	require.True(t, decodeLegacy([]byte("models: {defaultContextWindowTokens: 70}\nagentRunTimeoutSeconds: 25\nstreamRunTimeoutSeconds: 65\nlexMinify: {enabled: true, level: 4}"), &limits))
	limits.Budgets.merge(&doc)
	require.Nil(t, before.StreamRunTimeoutSeconds)
	require.Equal(t, 40, doc.Runtime.Models.DefaultContextWindowTokens)
	require.Equal(t, new(0), doc.Tuning.AgentRunTimeoutSeconds)
	require.Equal(t, new(65), doc.Tuning.StreamRunTimeoutSeconds)
	require.Equal(t, new(false), doc.Tuning.LexMinifyEnabled)
	require.Equal(t, new(4), doc.Tuning.LexMinifyLevel)
}
