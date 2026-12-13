package agentd

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/browser/chromium"
	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
)

func TestBrowserSessionConsent(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "chat.sqlite"), MaxOpenConns: 1})
	require.NoError(t, err)
	defer db.Close()
	store := databases.NewSQLiteChatStore(db)
	_, err = store.EnsureSession(ctx, nil, "session", "Chat")
	require.NoError(t, err)
	_, err = store.SetSessionProject(ctx, nil, "session", "p")
	require.NoError(t, err)
	svc, err := browser.New(ctx, db, &chromium.Driver{}, make([]byte, 32))
	require.NoError(t, err)
	chat, err := browser.NewChat(svc, []string{"https://fixture.invalid"})
	require.NoError(t, err)
	defer chat.Close()
	a := &app{chatStore: store, cfg: &config.Config{}, browserChat: chat}
	call := func(method, body, header string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/browser/session?session_id=session", strings.NewReader(body))
		r.Header.Set("X-Manifold-Browser", header)
		a.browserSession(w, r)
		return w.Code
	}
	require.Equal(t, 204, call("GET", "", ""))
	a.cfg.Browser.Enabled = true
	a.cfg.Browser.Headless.Enabled = true
	const grant = `{"origin":"https://fixture.invalid","project":"p"}`
	require.Equal(t, 403, call("POST", grant, ""))
	require.Equal(t, 403, call("POST", strings.Replace(grant, `"p"`, `"previous"`, 1), "1"))
	require.Equal(t, 200, call("POST", grant, "1"))
	require.Equal(t, "https://fixture.invalid", chat.Status(0, "session", "p").Origin)
	require.Equal(t, 200, call("DELETE", "", "1"))
	require.Empty(t, chat.Status(0, "session", "p").Origin)
	patch := func(body string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PATCH", "/api/browser/settings", strings.NewReader(body))
		r.Header.Set("X-Manifold-Browser", "1")
		a.browserSettings(w, r)
		return w.Code
	}
	const prefs = `{"paused":true,"textOnly":true,"noEdits":true,"revision":0}`
	require.Equal(t, 400, patch(`{"paused":true}`))
	require.Equal(t, 200, patch(prefs))
	require.Equal(t, 409, patch(prefs))
	require.Equal(t, 403, call("POST", grant, "1"))
	a.cfg.Auth.Enabled = true
	require.Equal(t, 401, call("POST", grant, "1"))
}
