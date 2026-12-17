package agentd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/browser/chromium"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/persistence/sqlite"
)

// Exercise both startup decisions without opening a listener or starting a browser.
func TestDesktopChromeStartup(t *testing.T) {
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "app.sqlite"), MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	for _, tc := range []struct {
		name                    string
		configure               func(*config.Config, *ServerOptions)
		noDB, available, drafts bool
	}{
		{name: "normal desktop", available: true},
		{name: "explicit disable beats the default", configure: func(c *config.Config, o *ServerOptions) {
			c.Browser.ChromeExplicitlyDisabled = true
			o.DefaultDesktopChrome = true
		}},
		{name: "legacy enable requires token", configure: func(c *config.Config, o *ServerOptions) {
			c.Browser.Enabled, c.Browser.Chrome.Enabled = true, true
			o.AccessToken = ""
		}},
		{name: "explicit opt out", configure: func(c *config.Config, _ *ServerOptions) { c.Browser.ChromeExplicitlyDisabled = true }},
		{name: "no SQLite", noDB: true},
		{name: "shared runtime", configure: func(_ *config.Config, o *ServerOptions) { o.SingleUser = false }},
		{name: "public listener", configure: func(_ *config.Config, o *ServerOptions) { o.LoopbackOnly = false }},
		{name: "missing desktop token", configure: func(_ *config.Config, o *ServerOptions) { o.AccessToken = "" }},
		{name: "writes alone", available: true, configure: func(c *config.Config, _ *ServerOptions) { c.Browser.ConnectedWrites = true }},
		{name: "drafts alone", available: true, configure: func(c *config.Config, _ *ServerOptions) { c.Browser.Chrome.Drafts = true }},
		{name: "both draft gates", available: true, drafts: true, configure: func(c *config.Config, _ *ServerOptions) {
			c.Browser.Chrome.Drafts = true
			c.Browser.ConnectedWrites = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := ServerOptions{SingleUser: true, LoopbackOnly: true, AccessToken: "fixture", DefaultDesktopChrome: true}
			var cfg config.Config
			cfg.Auth.Enabled = true
			if tc.configure != nil {
				tc.configure(&cfg, &opts)
			}
			applyDesktopDefaults(&cfg, opts)
			require.Equal(t, !opts.SingleUser, cfg.Auth.Enabled)
			storage := db
			if tc.noDB {
				storage = nil
			}
			broker := newDesktopChrome(t.Context(), &cfg, storage)
			if !tc.available {
				require.Nil(t, broker)
				return
			}
			require.NotNil(t, broker)
			t.Cleanup(broker.Close)
			require.Equal(t, browser.ChromeStatus{Drafts: tc.drafts}, broker.Status())
			require.Nil(t, broker.Chat())
			a := &app{cfg: &cfg, chromeBrowser: broker}
			require.JSONEq(t, `{"disconnected":true}`, chromeTestRequest(t, a, "A", http.MethodGet, "", http.StatusOK))
			chromeTestRequest(t, a, "A", http.MethodPost, "{}", http.StatusConflict)
			body := policyRequest(t, a, "GET", "", 200)
			require.Contains(t, body, `"chrome":true`)
			require.Contains(t, body, `"managed":false`)
			require.Nil(t, broker.Chat())
		})
	}
}

func policyRequest(t *testing.T, a *app, method, body string, want int) string {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/browser/settings", strings.NewReader(body))
	r.Header.Set(desktopauth.HeaderName, "fixture")
	r.Header.Set("X-Manifold-Browser", "1")
	desktopAccessHandler("fixture", false, http.HandlerFunc(a.browserSettings)).ServeHTTP(w, r)
	require.Equal(t, want, w.Code)
	return w.Body.String()
}

func TestBrowserPolicyModes(t *testing.T) {
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "policy.db"), MaxOpenConns: 1})
	require.NoError(t, err)
	defer db.Close()
	a := &app{cfg: &config.Config{}}
	policyRequest(t, a, "GET", "", 204)
	a.cfg.Browser.Enabled = true
	a.cfg.Browser.Chrome.Enabled = true
	a.chromeBrowser = newDesktopChrome(t.Context(), a.cfg, db)
	defer a.chromeBrowser.Close()
	const patch = `{"revision":0,"paused":true,"textOnly":true,"noEdits":true}`
	for _, method := range []string{"GET", "PATCH"} {
		w := httptest.NewRecorder()
		a.browserSettings(w, httptest.NewRequest(method, "/api/browser/settings", strings.NewReader(patch)))
		require.Equal(t, 403, w.Code)
	}
	body := policyRequest(t, a, "PATCH", patch, 200)
	require.Contains(t, body, `"revision":1`)
	policyRequest(t, a, "PATCH", patch, 409)
	require.Equal(t, browser.ChromeStatus{}, a.chromeBrowser.Status())
	a.chromeBrowser.Close()
	a.chromeBrowser = newDesktopChrome(t.Context(), a.cfg, db)
	defer a.chromeBrowser.Close()
	require.JSONEq(t, body, policyRequest(t, a, "GET", "", 200))
	svc, err := browser.New(t.Context(), db, &chromium.Driver{}, make([]byte, 32))
	require.NoError(t, err)
	const site = "https://fixture.invalid"
	a.browserChat, err = browser.NewChat(svc, []string{site})
	require.NoError(t, err)
	defer a.browserChat.Close()
	a.cfg.Browser.Headless.Enabled = true
	require.ErrorIs(t, a.browserChat.Arm(0, "a", "project", site), browser.Denied)
	both := policyRequest(t, a, "PATCH", `{"revision":1,"paused":false,"textOnly":true,"noEdits":true}`, 200)
	require.Contains(t, both, `"chrome":true`)
	require.Contains(t, both, `"managed":true`)
	require.NoError(t, a.browserChat.Arm(0, "a", "project", site))
	require.True(t, a.browserChat.Status(0, "a", "project").TextOnly)
	policyRequest(t, a, "PATCH", strings.Replace(patch, "0", "2", 1), 200)
	a.cfg.Browser.Chrome.Enabled = false
	saved := policyRequest(t, a, "PATCH", `{"revision":3,"paused":false,"textOnly":true,"noEdits":true}`, 200)
	require.Contains(t, saved, `"chrome":false`)
	require.Empty(t, a.browserChat.Status(0, "a", "project").Origin)
}
