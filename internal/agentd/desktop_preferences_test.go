package agentd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/desktopauth"

	"github.com/stretchr/testify/require"
)

type desktopEdit func(body string, code int) string

func preferenceFixture(t *testing.T) (*app, desktopEdit) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	const original = "workdir: .\n"
	require.NoError(t, os.WriteFile("config.yaml", []byte(original), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	d, _ := profileFixture(t)
	a := &app{cfg: &cfg, desktopSettings: d, singleUser: true}
	h := desktopauth.Middleware("fixture", a.agentdConfigHandler())
	return a, func(body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPatch, "/api/config", strings.NewReader(body))
		r.Header.Set(desktopauth.HeaderName, "fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, code, w.Code)
		source, err := os.ReadFile("config.yaml")
		require.NoError(t, err)
		require.Equal(t, original, string(source))
		return w.Body.String()
	}
}

func TestDesktopDecisionRevision(t *testing.T) {
	a, send := preferenceFixture(t)
	const save = `{"settingsRevision":0,"configPatch":{"decisions":{"endpoint":"https://example.invalid/v1/decisions","model":"sample"}}}`
	const reset = `{"settingsRevision":1,"configPatch":{"decisions":{"endpoint":"","model":""}}}`
	for _, body := range []string{
		strings.Replace(save, `"settingsRevision":0,`, "", 1),
		strings.Replace(save, `"settingsRevision":0`, `"settingsRevision":null`, 1),
		strings.Replace(save, `"model"`, `"apiKey"`, 1),
		strings.Replace(save, "example.invalid", "sample@example.invalid", 1),
		strings.Replace(save, "sample", "", 1),
		strings.Replace(save, "sample", "bad\\nmodel", 1),
		strings.Replace(save, `"decisions":`, `"other":{},"decisions":`, 1),
		strings.Replace(save, `"decisions":`, `"Decisions":`, 1),
		`{"settingsRevision":0,"configPatch":{"__root":{"decisions":{}}}}`,
	} {
		send(body, 400)
	}
	a.singleUser = false
	send(save, 403)
	a.singleUser = true
	require.Contains(t, send(save, 200), `"settingsRevision":1`)
	send(save, 200)
	want := config.DecisionsConfig{Endpoint: "https://example.invalid/v1/decisions", Model: "sample"}
	require.Equal(t, want, a.decisionDefaults())
	require.Equal(t, want, a.currentAgentdSettings().ServerConfig.Decisions)
	require.Equal(t, "sample", a.decisionPresets()[0].Model)
	send(strings.Replace(reset, "1", "0", 1), 409)
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, want, cfg.Decisions)
	send(reset, 200)
	require.Equal(t, config.DecisionsConfig{}, a.decisionDefaults())
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, config.DecisionsConfig{}, cfg.Decisions)
}
