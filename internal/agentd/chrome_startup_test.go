package agentd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/config"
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
			broker := newDesktopChrome(&cfg, storage)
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
			w := httptest.NewRecorder()
			a.browserSettings(w, httptest.NewRequest(http.MethodGet, "/api/browser/settings", nil))
			require.Equal(t, http.StatusNoContent, w.Code, "restrictions currently require the managed driver")
		})
	}
}
