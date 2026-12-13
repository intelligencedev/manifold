package agentd

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

func TestDesktopSafariHealth(t *testing.T) {
	t.Setenv("MANIFOLD_SAFARI_CDHASH", "")
	a := &app{cfg: &config.Config{}}
	call := func(token, method, header, site, query string, want int) string {
		r := httptest.NewRequest(method, "/api/browser/safari/health"+query, nil)
		r.Header.Set(desktopauth.HeaderName, "test")
		r.Header.Set("X-Manifold-Browser", header)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		desktopAccessHandler(token, false, http.HandlerFunc(a.safariHealthCheck)).ServeHTTP(w, r)
		require.Equal(t, want, w.Code)
		return w.Body.String()
	}
	call("", "POST", "1", "", "", 403)
	call("wrong", "POST", "1", "", "", 401)
	call("test", "GET", "1", "", "", 405)
	call("test", "POST", "", "", "", 403)
	call("test", "POST", "1", "cross-site", "", 403)
	call("test", "POST", "1", "", "?app=unsafe", 400)
	check := func() string { return call("test", "POST", "1", "same-origin", "", 200) }
	require.JSONEq(t, `{"status":"off"}`, check())
	a.cfg.Browser.Safari.Enabled = true
	require.JSONEq(t, `{"status":"off"}`, check())
	a.cfg.Browser.Enabled = true
	if runtime.GOOS == "darwin" {
		require.JSONEq(t, `{"status":"unconfigured"}`, check())
	} else {
		require.JSONEq(t, `{"status":"unsupported"}`, check())
	}
	a.cfg.Auth.Enabled = true
	call("test", "POST", "1", "", "", 403)
}
