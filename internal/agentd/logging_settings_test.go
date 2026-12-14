package agentd

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

func TestDesktopLogLevel(t *testing.T) {
	// One process-wide logger. Run outside parallel tests.
	old := zerolog.GlobalLevel()
	t.Cleanup(func() { zerolog.SetGlobalLevel(old) })
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	d, keys := profileFixture(t)
	a := &app{desktopSettings: d, singleUser: true, cfg: &config.Config{LogPath: "private-log"}}
	h := desktopauth.Middleware("test", http.HandlerFunc(a.loggingSettings))
	do := func(method, body string, code int) loggingStatus {
		req := httptest.NewRequest(method, "/api/settings/logging", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "test")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		require.Equal(t, code, rr.Code, rr.Body.String())
		require.NotContains(t, rr.Body.String(), "private")
		var out loggingStatus
		if code == 200 {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
		}
		return out
	}
	denied := httptest.NewRecorder()
	a.loggingSettings(denied, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 403, denied.Code)
	do("DELETE", "", 405)
	require.Equal(t, "info", do("GET", "", 200).Level)
	for _, bad := range []string{`{"level":"warn"}`, `{"revision":0,"level":"disabled"}`, `{"revision":0,"level":"warn","path":"private"}`, `{"revision":0,"level":"warn"}{}`} {
		do("PUT", bad, 400)
	}
	const change = `{"revision":0,"level":"warn"}`
	for range 2 {
		require.Equal(t, loggingStatus{Revision: 1, Level: "warn"}, do("PUT", change, 200))
	}
	require.Equal(t, zerolog.WarnLevel, zerolog.GlobalLevel())
	do("PUT", `{"revision":0,"level":"debug"}`, 409)
	cfg := config.Config{}
	restore := desktopSettings{dir: d.dir, write: writeSettingsFile, keys: keys}
	require.NoError(t, restore.restore(&cfg))
	require.Equal(t, "warn", cfg.LogLevel)
	require.True(t, restore.current.BeforeSetup)
	d.write = func(string, []byte) error { return errors.New("private") }
	do("PUT", `{"revision":1,"level":"debug"}`, 500)
	require.Equal(t, "warn", do("GET", "", 200).Level)
	for _, level := range []string{"trace", "debug", "info", "warn", "error"} {
		require.True(t, validLogLevel(level))
	}
}

func TestDesktopLaunchProjection(t *testing.T) {
	t.Parallel()
	d, _ := profileFixture(t)
	d.current.Revision = 9
	d.current.Execution = executionPreferences{Sandbox: "permissive"}
	a := &app{cfg: &config.Config{LogPath: "private/path"}, desktopSettings: d}
	cfg := *a.cfg
	settings := agentdSettings{LogPath: cfg.LogPath, ConfigSource: "private/path"}
	a.projectLaunchSettings(&settings, &cfg)
	require.Equal(t, uint64(9), settings.SettingsRevision)
	require.Equal(t, "permissive", settings.SandboxModePending)
	require.Empty(t, settings.ConfigSource)
	require.Empty(t, settings.LogPath)
	require.Empty(t, cfg.LogPath)
	require.Equal(t, "private/path", a.cfg.LogPath)
}
