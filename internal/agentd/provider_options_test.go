package agentd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestProviderOptionsRevisionAndSecrecy(t *testing.T) {
	t.Parallel()
	a, path, _ := newSetupApp(t)
	d, keys := profileFixture(t)
	a.desktopSettings = d
	a.primaryCredentialStore = keys
	a.singleUser = true
	a.httpClient = &http.Client{}
	client := testPrimary("fixture-before", "fixture-model")
	require.NoError(t, d.commit(0, client))
	require.NoError(t, d.restore(a.cfg))
	patch := func(rev int, value string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		a.agentdConfigHandler()(rr, httptest.NewRequest(http.MethodPatch, "/api/config/agentd", strings.NewReader(fmt.Sprintf(`{"providerRevision":%d,"configPatch":{"providerOptions":%s}}`, rev, value))))
		return rr
	}
	opts := `{"extraHeaders":{"X-Private":"fixture-header"},"extraParams":{"reasoning_effort":"low"}}`
	rr := patch(1, opts)
	require.Equal(t, 200, rr.Code)
	require.NotContains(t, rr.Body.String(), "fixture-header")
	require.NotContains(t, rr.Body.String(), "llmClient:\\n")
	require.NotContains(t, rr.Body.String(), "fixture-before")
	var snapshot struct {
		ProviderRevision int
		ProviderOptions  map[string]any
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &snapshot))
	require.Equal(t, 2, snapshot.ProviderRevision)
	require.NotNil(t, snapshot.ProviderOptions["extraParams"])
	require.Equal(t, 409, patch(1, opts).Code)
	require.Equal(t, 400, patch(2, `{"endpoint":"http://other.invalid"}`).Code)
	require.Equal(t, 400, patch(2, `{"extraHeaders":{"Authorization":"secret"}}`).Code)
	require.Equal(t, 400, patch(2, `{"extraHeaders":{"X-Split":"abc\n123"}}`).Code)
	require.Equal(t, 2, int(d.current.Revision))
	require.NoFileExists(t, path)
	fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, client.ActiveAPIKey(), cfg.LLMClient.ActiveAPIKey())
	require.Equal(t, "low", cfg.LLMClient.OpenAI.ExtraParams["reasoning_effort"])
	require.Equal(t, "fixture-header", cfg.LLMClient.OpenAI.ExtraHeaders["X-Private"])
	for _, name := range []string{settingsName, previousSettingsName, "credentials.json"} {
		raw, err := os.ReadFile(filepath.Join(d.dir, name))
		require.NoError(t, err)
		require.NotContains(t, string(raw), "fixture-header")
		require.NotContains(t, string(raw), "fixture-before")
	}
}
