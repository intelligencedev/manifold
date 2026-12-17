package agentd

import (
	"encoding/json"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChromeLaunchPreferences(t *testing.T) {
	d, keys := profileFixture(t)
	cfg := &config.Config{}
	cfg.Browser.Chrome.Origins = []string{"https://docs.example.org"}
	opts := ServerOptions{SingleUser: true, LoopbackOnly: true, DefaultDesktopChrome: true, AccessToken: "synthetic-desktop-access-token"}
	applyDesktopDefaults(cfg, opts)
	a := &app{cfg: cfg, singleUser: true, desktopSettings: d}
	h := desktopauth.Middleware("synthetic-desktop-access-token", http.HandlerFunc(a.chromePreferences))
	call := func(method, body, token string, code int) chromePreferenceStatus {
		t.Helper()
		r := httptest.NewRequest(method, "/api/settings/chrome", strings.NewReader(body))
		r.Header.Set(desktopauth.HeaderName, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, code, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "synthetic-desktop-access-token")
		var state chromePreferenceStatus
		if code == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
		}
		return state
	}
	call("GET", "", "", 401)
	state := call("GET", "", "synthetic-desktop-access-token", 200)
	require.True(t, state.Active.Enabled)
	require.True(t, state.Active.Restricted)
	require.False(t, state.Active.Drafts)
	const patch = `{"revision":0,"next":{"enabled":false,"restricted":true,"origins":["https://docs.example.org"],"drafts":false}}`
	for _, bad := range []string{"https://*", "http://example.org", "https://127.0.0.1", "https://example.org/path", "https://x@docs.example.org", "https://localhost", "https://docs.example.org:443", "https://example.local", "https://docs.example.org?secret", ""} {
		call("PUT", strings.ReplaceAll(patch, "https://docs.example.org", bad), "synthetic-desktop-access-token", 400)
	}
	for _, bad := range []string{strings.ReplaceAll(patch, `"restricted":true`, `"restricted":false`), strings.ReplaceAll(patch, `"drafts":false`, `"drafts":true`), strings.ReplaceAll(patch, `"https://docs.example.org"`, ""), strings.ReplaceAll(patch, `"enabled":false,`, ""), patch + "{}"} {
		call("PUT", bad, "synthetic-desktop-access-token", 400)
	}
	state = call("PUT", patch, "synthetic-desktop-access-token", 200)
	require.Equal(t, uint64(1), state.Revision)
	require.True(t, state.Active.Enabled)
	require.False(t, state.Next.Enabled)
	call("PUT", patch, "synthetic-desktop-access-token", 200)
	call("PUT", strings.Replace(patch, "false", "true", 1), "synthetic-desktop-access-token", 409)
	require.NoError(t, d.commit(1, testPrimary("key", "model")))
	fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	require.NoError(t, fresh.restore(cfg))
	opts.DefaultDesktopChrome = true
	cfg.Browser.Enabled = true
	cfg.Browser.Chrome.Enabled = true
	applyDesktopDefaults(cfg, opts)
	fresh.applyChrome(cfg, opts)
	require.False(t, cfg.Browser.AllowsRoute("chrome"))
	require.Equal(t, []string{"https://docs.example.org"}, cfg.Browser.Chrome.Origins)
	a.desktopSettings = fresh
	enable := `{"revision":2,"next":{"enabled":true,"restricted":true,"origins":["https://docs.example.org"],"drafts":true}}`
	call("PUT", enable, "synthetic-desktop-access-token", 200)
	require.NoError(t, d.restore(cfg))
	d.applyChrome(cfg, opts)
	require.True(t, cfg.Browser.AllowsRoute("chrome"))
	require.True(t, cfg.Browser.ConnectedWrites && cfg.Browser.Chrome.Drafts)
	opts.AccessToken = ""
	d.applyChrome(cfg, opts)
	require.False(t, cfg.Browser.AllowsRoute("chrome"))
	file := filepath.Join(d.dir, settingsName)
	stored, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NotContains(t, string(stored), "synthetic-desktop-access-token")
	require.NoError(t, os.WriteFile(file, []byte(strings.ReplaceAll(string(stored), "https://docs.example.org", "https://*")), 0600))
	require.ErrorIs(t, d.restore(cfg), errSetupInvalid)
}
