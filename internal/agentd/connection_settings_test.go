package agentd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

func TestConnectionSettings(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	a := &app{desktopSettings: d, singleUser: true}
	h := desktopauth.Middleware("fixture", http.HandlerFunc(a.connectionSettings))
	do := func(method, body string, code int) (reply connectionStatus) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/settings/connections", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, code, w.Code, w.Body.String())
		if code == http.StatusOK {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		}
		return reply
	}
	denied := httptest.NewRecorder()
	a.connectionSettings(denied, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusForbidden, denied.Code)
	do(http.MethodDelete, "", http.StatusMethodNotAllowed)
	require.Equal(t, []savedConnection{}, do(http.MethodGet, "", http.StatusOK).Connections)

	entry := func(id, provider, address string) string {
		return fmt.Sprintf(`{"id":%q,"name":"Home","provider":%q,"address":%q,"key":"home"}`, id, provider, address)
	}
	put := func(revision int, entries ...string) string {
		return fmt.Sprintf(`{"revision":%d,"connections":[%s]}`, revision, strings.Join(entries, ","))
	}
	good := entry("a", "local", "http://192.168.1.4:8080/v1")
	for name, bad := range map[string]string{
		"no revision":      `{"connections":[]}`,
		"no list":          `{"revision":0}`,
		"unknown field":    `{"revision":0,"connections":[],"apiKey":"private"}`,
		"unknown provider": put(0, entry("a", "elsewhere", "https://fixture.invalid")),
		"account provider": put(0, entry("a", "openai-account", "https://fixture.invalid")),
		"credentials":      put(0, entry("a", "local", "https://me:pass@fixture.invalid")),
		"no address":       put(0, entry("a", "local", "")),
		"no id":            put(0, entry("", "local", "https://fixture.invalid")),
		"same id twice":    put(0, good, good),
		"too many":         put(0, strings.Split(strings.Repeat(good+"|", maxConnections)+good, "|")...),
	} {
		t.Run(name, func(t *testing.T) { do(http.MethodPut, bad, http.StatusBadRequest) })
	}
	saved := do(http.MethodPut, put(0, good), http.StatusOK)
	require.Equal(t, uint64(1), saved.Revision)
	do(http.MethodPut, put(0), http.StatusConflict)

	fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	require.NoError(t, fresh.restore(&config.Config{}))
	a.desktopSettings = fresh
	require.Equal(t, saved, do(http.MethodGet, "", http.StatusOK))
	require.Empty(t, do(http.MethodPut, put(1), http.StatusOK).Connections)
}

func TestSetupUsesNamedKey(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer stored-value" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"primary"}]}`)
	}))
	defer server.Close()
	a, _, mux := newSetupApp(t)
	d, keys := profileFixture(t)
	a.singleUser, a.desktopSettings, a.primaryCredentialStore = true, d, keys
	a.httpClient = server.Client()
	a.namedSecretsStore = newTestSecretsStore(t, "home", "stored-value")

	body := func(extra string) string {
		return fmt.Sprintf(`{"provider":"local","baseUrl":%q,"model":"primary","expectedRevision":0,%s}`, server.URL, extra)
	}
	list := func(extra string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.setupModelsHandler()(w, httptest.NewRequest(http.MethodPost, "/api/setup/models", strings.NewReader(body(extra))))
		return w
	}
	require.Equal(t, http.StatusBadRequest, list(`"apiKey":"","keyName":"gone"`).Code)
	require.Equal(t, http.StatusBadRequest, list(`"apiKey":"typed","keyName":"home"`).Code)
	listed := list(`"apiKey":"","keyName":"home"`)
	require.JSONEq(t, `{"models":["primary"]}`, listed.Body.String())

	missing := postSetup(t, mux, body(`"apiKey":"","keyName":"gone"`))
	require.Equal(t, http.StatusBadRequest, missing.Code)
	done := postSetup(t, mux, body(`"apiKey":"","keyName":"home"`))
	require.Equal(t, http.StatusOK, done.Code, done.Body.String())
	require.NotContains(t, done.Body.String(), "stored-value")
	require.Equal(t, "stored-value", a.cfg.LLMClient.ActiveAPIKey())

	// The active key serves another model at the same address, and no other.
	require.JSONEq(t, `{"models":["primary"]}`, list(`"apiKey":"","keepKey":true`).Body.String())
	elsewhere := fmt.Sprintf(`{"provider":"local","baseUrl":%q,"model":"primary","expectedRevision":1,"apiKey":"","keepKey":true}`, server.URL+"/other")
	refused := postSetup(t, mux, elsewhere)
	require.Equal(t, http.StatusBadRequest, refused.Code)
	require.Contains(t, refused.Body.String(), "Enter the key")
	kept := postSetup(t, mux, strings.Replace(body(`"apiKey":"","keepKey":true`), `"expectedRevision":0`, `"expectedRevision":1`, 1))
	require.Equal(t, http.StatusOK, kept.Code, kept.Body.String())
	require.Equal(t, "stored-value", a.cfg.LLMClient.ActiveAPIKey())
}
