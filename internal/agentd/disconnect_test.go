package agentd

import (
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDisconnectOnQuit(t *testing.T) {
	d, keys := profileFixture(t)
	active := testPrimary("private", "selected")
	require.NoError(t, d.commit(0, active))
	ref := d.current.Primary.reference()
	a := &app{cfg: &config.Config{LLMClient: active}, singleUser: true, desktopSettings: d}
	h := desktopauth.Middleware("fixture", http.HandlerFunc(a.disconnectPrimary))
	post := func(body, token string, code int) {
		req := httptest.NewRequest(http.MethodPost, "/api/settings/provider/disconnect", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, token)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		require.Equal(t, code, rr.Code)
		require.NotContains(t, rr.Body.String(), "private")
	}
	post(`{"revision":1}`, "", 401)
	post(`{"revision":0}`, "fixture", 409)
	post(`{"revision":1,"extra":1}`, "fixture", 400)
	post(`{"revision":1}`, "fixture", 200)
	post(`{"revision":1}`, "fixture", 200)
	require.Equal(t, uint64(2), d.current.Revision)
	require.Equal(t, "selected", a.cfg.LLMClient.ActiveModel(), "quit boundary")
	fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	cfg := config.Config{LLMClient: active}
	cfg.Summary.LLMClient = active
	require.NoError(t, fresh.restore(&cfg))
	require.Empty(t, cfg.LLMClient.ActiveAPIKey())
	require.Empty(t, cfg.Summary.LLMClient.ActiveAPIKey())
	require.False(t, (&app{cfg: &cfg, singleUser: true}).hasPrimaryCredential())
	provider, err := a.buildProvider(cfg.LLMClient)
	require.NoError(t, err)
	_, err = provider.Chat(t.Context(), nil, nil, "stale")
	require.ErrorContains(t, err, "Settings")
	_, exists, err := keys.Load(ref)
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, fresh.commitPreferences(2, func(doc *settingsDocument) { doc.Execution = executionPreferences{MaxSteps: 12, Sandbox: "enforced"} }))
	_, exists, err = keys.Load(ref)
	require.NoError(t, err)
	require.False(t, exists)
	require.NoError(t, fresh.commit(3, testPrimary("next", "new")))
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "new", cfg.LLMClient.ActiveModel())
}
