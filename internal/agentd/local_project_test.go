package agentd

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/projects"
)

func TestLocalProjectPreference(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc := projects.NewService(t.TempDir(), "")
	first, err := svc.CreateProject(ctx, systemUserID, "first")
	require.NoError(t, err)
	second, err := svc.MountProject(ctx, systemUserID, "second", t.TempDir())
	require.NoError(t, err)
	other, err := svc.CreateProject(ctx, 1, "unrelated")
	require.NoError(t, err)
	a := &app{singleUser: true, cfg: &config.Config{}, projectsService: svc}
	file := filepath.Join(t.TempDir(), "profile.db")
	open := func() func() error {
		db, err := sqlite.Open(ctx, sqlite.Config{Path: file})
		require.NoError(t, err)
		a.userPrefsStore = databases.NewSQLiteUserPreferencesStore(db)
		return db.Close
	}
	closeFirst := open()
	require.NoError(t, a.userPrefsStore.SetActiveProject(ctx, systemUserID, first.ID))
	const token = "synthetic-desktop-access-token"
	const path = "/api/settings/active-project"
	router := newRouter(a)
	h := desktopauth.Middleware(token, router)
	call := func(url, method, body, site string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, token)
		req.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		if status == 200 {
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
		}
		return w.Body.String()
	}
	for _, url := range []string{"/api/me", "/api/me/preferences", "/api/me/preferences/project", "/api/users", "/auth/login"} {
		call(url, "GET", "", "", 404)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	require.Equal(t, 403, w.Code)
	get := func(id string) {
		t.Helper()
		require.JSONEq(t, `{"activeProjectId":"`+id+`"}`, call(path, "GET", "", "", 200))
	}
	put := func(id string, status int) { t.Helper(); call(path, "PUT", `{"activeProjectId":"`+id+`"}`, "", status) }
	get(first.ID)
	call(path, "PUT", `{"activeProjectId":""}`, "cross-site", 403)
	for _, bad := range []string{`{}`, `{"activeProjectId":null}`, `{"activeProjectId":"","userId":1}`, `{"activeProjectId":""}{}`} {
		call(path, "PUT", bad, "", 400)
	}
	put(other.ID, 404)
	get(first.ID)
	put(second.ID, 200)
	require.NoError(t, closeFirst())
	closeSecond := open()
	defer closeSecond()
	get(second.ID)
	require.NoError(t, svc.UnmountProject(ctx, systemUserID, second.ID))
	get("")
	put(second.ID, 404)
	put(first.ID, 200)
	put("", 200)
	get("")
	a.singleUser = false
	call(path, "GET", "", "", 403)
}
