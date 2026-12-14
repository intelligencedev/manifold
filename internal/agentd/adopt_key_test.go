package agentd

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func TestAdoptPreviousDesktopKey(t *testing.T) {
	t.Parallel()
	a, _, mux := newSetupApp(t)
	a.singleUser = true
	d, keys := profileFixture(t)
	a.desktopSettings, a.primaryCredentialStore = d, keys
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Header.Get("Authorization") != "Bearer synthetic-previous" || r.URL.Path != "/v1/models" {
			t.Error("unexpected verification")
		}
		fmt.Fprint(w, `{"data":[{"id":"fixture"}]}`)
	}))
	defer server.Close()
	a.httpClient = server.Client()
	const raw = "llm_client:\n  provider: local\n"
	path := filepath.Join(d.dir, "config.yml")
	require.NoError(t, os.WriteFile(path, []byte(raw), 0600))
	require.NoError(t, keys.Save("local", "synthetic-previous"))
	a.cfg.ConfigPath = path
	a.cfg.ConfigDigest = sha256.Sum256([]byte(raw))
	endpoint := server.URL + "/v1"
	a.cfg.LLMClient = config.LLMClientConfig{Provider: "local", OpenAI: config.OpenAIConfig{BaseURL: endpoint, Model: "fixture"}}
	require.NoError(t, hydratePrimaryCredential(a.cfg, keys))
	d.prepareImport(a.cfg)
	status := func() bool {
		w := httptest.NewRecorder()
		a.setupStatusHandler()(w, httptest.NewRequest(http.MethodGet, "/api/setup/status", nil))
		require.NotContains(t, w.Body.String(), "synthetic-previous")
		require.NotContains(t, w.Body.String(), path)
		var result struct {
			LegacyKey bool   `json:"legacyKey"`
			Endpoint  string `json:"endpoint"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		if result.LegacyKey {
			require.Equal(t, endpoint, result.Endpoint)
		}
		return result.LegacyKey
	}
	require.True(t, status())
	for _, endpoint := range []string{"https://other.example.org/v1", "https://user:pass@localhost/v1", "http://localhost/private", "http://localhost/v1?key=private", "http://localhost/v1#private", "http://127.0.0.1.example.org/v1"} {
		changed := a.cfg.LLMClient
		changed.SetActiveBaseURL(endpoint)
		require.False(t, d.offersLegacyKey(changed))
	}
	require.Zero(t, count.Load())
	post := func(provider, base, model, key string, code int) {
		rr := postSetup(t, mux, fmt.Sprintf(`{"useLegacyKey":true,"provider":%q,"baseUrl":%q,"model":%q,"apiKey":%q}`, provider, base, model, key))
		require.Equal(t, code, rr.Code, rr.Body.String())
		require.NotContains(t, rr.Body.String(), "synthetic-previous")
	}
	post("local", endpoint+"/changed", "fixture", "", 400)
	post("local", endpoint, "different", "", 400)
	post("local", endpoint, "fixture", "other", 400)
	post("openai", endpoint, "fixture", "", 400)
	require.NoError(t, os.WriteFile(path, []byte("changed"), 0600))
	post("local", endpoint, "fixture", "", 400)
	require.Zero(t, count.Load())
	require.NoError(t, os.WriteFile(path, []byte(raw), 0600))
	require.NoError(t, keys.Save("local", "replaced-credential"))
	post("local", endpoint, "fixture", "", 400)
	require.Zero(t, count.Load())
	require.NoError(t, keys.Save("local", "synthetic-previous"))
	require.NoFileExists(t, filepath.Join(d.dir, settingsName))
	require.NoError(t, os.WriteFile(path, []byte(raw), 0600))
	post("local", endpoint, "fixture", "", 200)
	require.Equal(t, int32(1), count.Load())
	require.False(t, status())
	require.NotEmpty(t, d.current.Primary.KeyID)
	stored, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(stored), "synthetic-previous")
	restored := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	var next config.Config
	require.NoError(t, restored.restore(&next))
	require.Equal(t, "synthetic-previous", next.LLMClient.ActiveAPIKey())
	require.Equal(t, endpoint, next.LLMClient.ActiveBaseURL())
	require.Equal(t, "fixture", next.LLMClient.ActiveModel())
}
