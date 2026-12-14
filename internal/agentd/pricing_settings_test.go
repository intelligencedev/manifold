package agentd

import (
	"encoding/json"
	"errors"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/observability"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDesktopPricing(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	rec := observability.NewLogRecorder()
	defer rec.Shutdown(t.Context())
	a := &app{desktopSettings: d, singleUser: true, recorder: rec}
	h := desktopauth.Middleware("fixture", http.HandlerFunc(a.pricingSettings))
	do := func(method, body string, code int) pricingStatus {
		t.Helper()
		req := httptest.NewRequest(method, "/api/settings/pricing", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, code, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "private")
		var reply pricingStatus
		if code == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		}
		return reply
	}
	denied := httptest.NewRecorder()
	a.pricingSettings(denied, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 403, denied.Code)
	do("DELETE", "", 405)
	require.Equal(t, []observability.PriceRule{}, do("GET", "", 200).Rules)
	for _, bad := range []string{`{}`, `{"revision":0,"rules":null}`, `{"revision":0,"rules":[{}]}`, `{"revision":0,"rules":[],"unknown":"private"}`, `{"revision":0,"rules":[]}{}`} {
		do("PUT", bad, 400)
	}
	const save = `{"revision":0,"rules":[{"provider":"openai","model":"fixture","currency":"USD","from":"2025-02-01","input":1,"output":2}]}`
	first := do("PUT", save, 200)
	require.Equal(t, uint64(1), first.Revision)
	require.Len(t, first.Rules, 1)
	require.Equal(t, first, do("PUT", save, 200))
	do("PUT", `{"revision":0,"rules":[]}`, 409)
	reopen := func() *desktopSettings {
		fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
		require.NoError(t, fresh.restore(&config.Config{}))
		return fresh
	}
	a.desktopSettings = reopen()
	require.Equal(t, first, do("GET", "", 200))
	a.desktopSettings.write = func(string, []byte) error { return errors.New("private") }
	const clearRates = `{"revision":1,"rules":[]}`
	do("PUT", clearRates, 500)
	require.Equal(t, first, do("GET", "", 200))
	a.desktopSettings = reopen()
	require.Equal(t, uint64(2), do("PUT", clearRates, 200).Revision)
	require.Equal(t, []observability.PriceRule{}, reopen().current.Prices)
}
