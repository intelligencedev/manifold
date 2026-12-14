package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"manifold/internal/config"
	"manifold/internal/desktopauth"

	"github.com/stretchr/testify/require"
)

func TestEmbeddingPreferences(t *testing.T) {
	d, keys := profileFixture(t)
	cfg := &config.Config{}
	cfg.Embedding.APIKey = "private-legacy"
	cfg.Embedding.Headers = map[string]string{"X-Other": "private-header"}
	cfg.Databases.Vector.Dimensions = 2
	a := &app{cfg: cfg, singleUser: true, desktopSettings: d, namedSecretsStore: newTestSecretsStore(t, "embed-secret", "private-token")}
	var probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		if r.Header.Get("Authorization") != "Bearer private-token" || r.Header.Get("X-Other") != "" {
			http.Error(w, "private-marker", 401)
			return
		}
		if r.URL.Path != "/embed" {
			w.Write([]byte(`{"data":[{"embedding":[1]}]}`))
			return
		}
		w.Write([]byte(`{"data":[{"embedding":[1,2]}]}`))
	}))
	defer srv.Close()
	handler := desktopauth.Middleware("test", http.HandlerFunc(a.embeddingSettings))
	send := func(method, body string, want int) embeddingStatus {
		req := httptest.NewRequest(method, "/api/settings/embeddings", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "test")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		require.Equal(t, want, rr.Code, rr.Body.String())
		require.NotContains(t, rr.Body.String(), "private-")
		var out embeddingStatus
		if want == 200 {
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
		}
		return out
	}
	rr := httptest.NewRecorder()
	a.embeddingSettings(rr, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 403, rr.Code)
	send("GET", "", 200)
	body := `{"revision":0,"next":{"enabled":true,"endpoint":"` + srv.URL + `","model":"small","path":"/embed","header":"Authorization","keyName":"embed-secret"}}`
	send("PUT", strings.Replace(body, "embed-secret", "missing", 1), 422)
	send("PUT", strings.Replace(body, "/embed", "//other.example", 1), 400)
	send("PUT", strings.Replace(body, "Authorization", "Content-Length", 1), 400)
	require.Zero(t, probes.Load())
	send("PUT", strings.Replace(body, "/embed", "/wrong", 1), 422)
	require.NoFileExists(t, filepath.Join(d.dir, settingsName))
	state := send("PUT", body, 200)
	require.Equal(t, uint64(1), state.Revision)
	require.True(t, state.Next.Enabled)
	require.Equal(t, "embed-secret", state.Next.KeyName)
	require.False(t, state.Active.Enabled)
	require.Equal(t, 2, state.Dimensions)
	require.Equal(t, "private-legacy", a.cfg.Embedding.APIKey)
	send("PUT", strings.Replace(body, "small", "other", 1), 409)
	require.Equal(t, int32(2), probes.Load())
	require.NoError(t, d.commitExecution(1, executionPreferences{Sandbox: "enforced", MaxSteps: 9}))
	require.NoError(t, d.commit(2, testPrimary("private-chat", "primary")))
	restarted := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	next := *cfg
	require.NoError(t, restarted.restore(&next))
	require.True(t, next.Embedding.Enabled)
	require.Empty(t, next.Embedding.APIKey)
	require.Empty(t, next.Embedding.Headers)
	require.Equal(t, "embed-secret", next.Embedding.APIKeySecret)
	require.Equal(t, 9, next.MaxSteps)
	raw, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-")
	disable := strings.NewReplacer("true", "false", `"revision":0`, `"revision":3`).Replace(body)
	state = send("PUT", disable, 200)
	require.False(t, state.Next.Enabled)
	require.Equal(t, int32(2), probes.Load())
}
