package agentd

import (
	"manifold/internal/projects"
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

func TestBrowserGrantEndsWhenMovingBetweenSavedProjects(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "chat.sqlite"), MaxOpenConns: 1})
	require.NoError(t, err)
	defer db.Close()
	store := databases.NewSQLiteChatStore(db)
	projectsService := projects.NewService(t.TempDir(), "")
	first, err := projectsService.CreateProject(ctx, systemUserID, "first")
	require.NoError(t, err)
	second, err := projectsService.CreateProject(ctx, systemUserID, "second")
	require.NoError(t, err)
	svc, err := browser.New(ctx, db, &chromium.Driver{}, make([]byte, 32))
	require.NoError(t, err)
	const origin = "https://fixture.invalid"
	chat, err := browser.NewManagedChat(svc, []string{origin}, true)
	require.NoError(t, err)
	defer chat.Close()
	a := &app{chatStore: store, projectsService: projectsService, cfg: &config.Config{}, browserChat: chat}
	for _, id := range []string{"move", "stay"} {
		_, err = store.EnsureSession(ctx, nil, id, "Chat")
		require.NoError(t, err)
		_, err = store.SetSessionProject(ctx, nil, id, first.ID)
		require.NoError(t, err)
		require.NoError(t, chat.Arm(systemUserID, id, first.ID, origin))
	}
	patch := func(id string) bool {
		request := httptest.NewRequestWithContext(ctx, "PATCH", "/", nil)
		_, ok := a.applyChatSessionPatch(httptest.NewRecorder(), request, nil, nil, "move", nil, &id)
		return ok
	}
	require.True(t, patch(first.ID))
	require.False(t, patch("missing"))
	require.Equal(t, origin, chat.Status(systemUserID, "move", first.ID).Origin)
	require.True(t, patch(second.ID))
	require.Empty(t, chat.Status(systemUserID, "move", first.ID).Origin)
	require.NoError(t, chat.Arm(systemUserID, "move", second.ID, origin))
	require.True(t, patch(first.ID))
	require.Empty(t, chat.Status(systemUserID, "move", first.ID).Origin)
	require.Empty(t, chat.Status(systemUserID, "move", second.ID).Origin)
	require.Equal(t, origin, chat.Status(systemUserID, "stay", first.ID).Origin)
}
