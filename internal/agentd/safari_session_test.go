package agentd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
)

func TestDesktopSafariSession(t *testing.T) {
	t.Setenv("MANIFOLD_SAFARI_CDHASH", "")
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "test.sqlite"), MaxOpenConns: 1})
	require.NoError(t, err)
	defer db.Close()
	store := databases.NewSQLiteChatStore(db)
	_, err = store.EnsureSession(t.Context(), nil, "chat", "test")
	require.NoError(t, err)
	_, err = store.SetSessionProject(t.Context(), nil, "chat", "p")
	require.NoError(t, err)
	a := &app{cfg: &config.Config{}, chatStore: store, safariSessions: browser.NewSafariSessions()}
	call := func(method, body, token string, want int) string {
		r := httptest.NewRequest(method, "/api/browser/safari/session?session_id=chat", strings.NewReader(body))
		r.Header.Set("X-Manifold-Browser", "1")
		r.Header.Set(desktopauth.HeaderName, "desktop")
		w := httptest.NewRecorder()
		desktopAccessHandler(token, false, http.HandlerFunc(a.safariSession)).ServeHTTP(w, r)
		require.Equal(t, want, w.Code)
		require.NotContains(t, w.Body.String(), "12345678")
		return w.Body.String()
	}
	call("GET", "", "desktop", 204)
	a.cfg.Browser.Enabled = true
	a.cfg.Browser.Safari.Enabled = true
	call("GET", "", "", 403)
	require.JSONEq(t, `{"active":false,"project":"p"}`, call("GET", "", "desktop", 200))
	for _, body := range []string{`{"project":"previous","code":"12345678"}`, `{"project":"p","code":"12345678","profile":"B"}`, `{"project":"p","code":"12345678"}`} {
		call("POST", body, "desktop", 403)
	}
	call("DELETE", "", "desktop", 204)
	a.cfg.Auth.Enabled = true
	call("GET", "", "desktop", 403)
}
