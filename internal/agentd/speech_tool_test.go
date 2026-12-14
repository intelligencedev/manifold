package agentd

import (
	"encoding/json"
	"manifold/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpeechToolUsesCommittedSettings(t *testing.T) {
	binding := &speechBinding{}
	tool := binding.tool(t.TempDir())
	raw := json.RawMessage(`{"text":"test","voice":"M1"}`)
	_, err := tool.Call(t.Context(), raw)
	require.Error(t, err)
	cfg := &config.Config{}
	a := ttsTestApp(cfg)
	binding.app.Store(a)
	_, err = tool.Call(t.Context(), raw)
	require.Error(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer resolved" || r.URL.Path != "/v1/audio/speech" {
			t.Error("configured speech endpoint or credential not used")
		}
		w.Write([]byte{0, 1})
	}))
	defer srv.Close()
	a.namedSecretsStore = newTestSecretsStore(t, "voice", "resolved")
	a.ttsOverride.Store(&config.TTSConfig{Engine: "openai", BaseURL: srv.URL + "/v1", APIKeySecret: "voice"})
	_, err = tool.Call(t.Context(), raw)
	require.NoError(t, err)
	a.ttsOverride.Store(&config.TTSConfig{Engine: "born", ModelDir: t.TempDir()})
	_, err = tool.Call(t.Context(), raw)
	require.Error(t, err)
}
