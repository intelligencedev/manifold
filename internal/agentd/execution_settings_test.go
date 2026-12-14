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

func TestExecutionSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	a := &app{cfg: &config.Config{MaxSteps: 10}, singleUser: true, desktopSettings: d}
	handler := desktopauth.Middleware("test", http.HandlerFunc(a.executionSettings))
	request := func(method, body string, code int) executionStatus {
		t.Helper()
		req := httptest.NewRequest(method, "/api/settings/execution", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "test")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		require.Equal(t, code, rr.Code, rr.Body.String())
		var state executionStatus
		if code == 200 {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &state))
		}
		return state
	}
	rr := httptest.NewRecorder()
	a.executionSettings(rr, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, http.StatusForbidden, rr.Code)
	live := request("GET", "", 200)
	require.Equal(t, 10, live.Active.MaxSteps)
	require.Equal(t, live.Active, live.Next)
	require.Equal(t, uint64(0), live.Revision)
	for _, bad := range []string{
		`{}`,
		`{"revision":0,"sandbox":"enforced"}`,
		`{"revision":0,"sandbox":"off","maxSteps":-1}`,
		`{"revision":0,"sandbox":"invalid","maxSteps":0}`,
		`{"revision":0,"sandbox":"enforced","maxSteps":3,"junk":true}`,
		`{"revision":0,"sandbox":"off","maxSteps":3}{}`,
	} {
		request("PUT", bad, 400)
	}
	require.NoFileExists(t, filepath.Join(d.dir, settingsName))
	const update = `{"revision":0,"sandbox":"permissive","maxSteps":0}`
	changed := request("PUT", update, 200)
	require.Equal(t, uint64(1), changed.Revision)
	require.Equal(t, live.Active, changed.Active)
	require.Zero(t, changed.Next.MaxSteps)
	require.Equal(t, "permissive", changed.Next.Sandbox)
	require.Equal(t, changed, request("PUT", update, 200))
	request("PUT", `{"revision":0,"sandbox":"off","maxSteps":8}`, 409)
	require.Equal(t, 10, a.cfg.MaxSteps)
	rr = httptest.NewRecorder()
	a.setupStatusHandler().ServeHTTP(rr, httptest.NewRequest("GET", "/api/setup/status", nil))
	require.Contains(t, rr.Body.String(), `"verified":false`)
	require.Contains(t, rr.Body.String(), `"state":"needs_setup"`)
	require.NoError(t, d.commit(changed.Revision, testPrimary("test-secret", "original")))
	request("PUT", `{"revision":2,"sandbox":"enforced","maxSteps":5}`, 200)
	fresh := desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, 5, cfg.MaxSteps)
	require.Equal(t, config.SandboxSourceDesktop, cfg.Exec.Sandbox.Resolution.Source)
	require.Equal(t, "test-secret", cfg.LLMClient.ActiveAPIKey())
	require.NoError(t, fresh.commit(3, testPrimary("changed-secret", "replacement")))
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, 5, cfg.MaxSteps)
	require.Equal(t, "changed-secret", cfg.LLMClient.ActiveAPIKey())
	data, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(data), "secret")
}

func TestExecutionSettingsFailedWritePreservesProvider(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	require.NoError(t, d.commit(0, testPrimary("fixture", "model")))
	before := d.current
	d.write = func(path string, data []byte) error {
		if filepath.Base(path) == settingsName {
			return os.ErrPermission
		}
		return writeSettingsFile(path, data)
	}
	require.Error(t, d.commitExecution(1, executionPreferences{MaxSteps: 2, Sandbox: "off"}))
	require.Equal(t, before, d.current)
	fresh := desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, before, fresh.current)
	require.Equal(t, "fixture", cfg.LLMClient.ActiveAPIKey())
}

func TestExecutionPreferencesUnmarshalJSON(t *testing.T) {
	t.Parallel()
	var prefs executionPreferences
	require.NoError(t, json.Unmarshal([]byte(`{"maxSteps":0,"sandbox":"enforced"}`), &prefs))
	require.Equal(t, executionPreferences{Sandbox: "enforced"}, prefs)
	for _, raw := range []string{`null`, `{}`, `{"sandbox":"off"}`, `{"maxSteps":null,"sandbox":"off"}`, `{"maxSteps":-1,"sandbox":"enforced"}`, `{"maxSteps":10,"sandbox":"off","unknown":1}`} {
		require.Error(t, json.Unmarshal([]byte(raw), &prefs), raw)
		require.Equal(t, executionPreferences{Sandbox: "enforced"}, prefs)
	}
}

func TestExecutionParallelismSurvivesOlderClientsAndRestart(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	cfg := &config.Config{MaxSteps: 10, MaxToolParallelism: 6}
	a := &app{cfg: cfg, singleUser: true, desktopSettings: d}
	h := desktopauth.Middleware("test", http.HandlerFunc(a.executionSettings))
	put := func(body string, status int) executionStatus {
		req := httptest.NewRequest(http.MethodPut, "/api/settings/execution", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "test")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		require.Equal(t, status, rr.Code, rr.Body.String())
		var state executionStatus
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &state))
		}
		return state
	}
	for _, bad := range []string{"-1", "1.5", `"3"`, "true"} {
		put(`{"revision":0,"maxSteps":1,"sandbox":"enforced","maxToolParallelism":`+bad+`}`, 400)
	}
	restart := func(want int) {
		fresh := desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
		next := config.Config{MaxToolParallelism: 6}
		require.NoError(t, fresh.restore(&next))
		require.Equal(t, want, next.MaxToolParallelism)
		require.Equal(t, 6, cfg.MaxToolParallelism)
	}
	legacy := put(`{"revision":0,"maxSteps":4,"sandbox":"enforced"}`, 200)
	require.Equal(t, new(6), legacy.Next.MaxToolParallelism)
	restart(6)
	state := put(`{"revision":1,"maxSteps":4,"sandbox":"enforced","maxToolParallelism":1}`, 200)
	require.Equal(t, new(6), state.Active.MaxToolParallelism)
	require.Equal(t, new(1), state.Next.MaxToolParallelism)
	restart(1)
	put(`{"revision":1,"maxSteps":4,"sandbox":"enforced","maxToolParallelism":2}`, 409)
	put(`{"revision":2,"maxSteps":7,"sandbox":"enforced"}`, 200)
	restart(1)
	put(`{"revision":3,"maxSteps":7,"sandbox":"enforced","maxToolParallelism":0}`, 200)
	restart(0)
}
