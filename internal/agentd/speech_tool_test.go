package agentd

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// The agent's speech tool must say why it failed. A stopped speech service is
// the common case, and blaming the engine or voice sends the user to the
// wrong setting.
func TestSpeechToolReportsCause(t *testing.T) {
	t.Parallel()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	down := "http://" + closed.Addr().String() + "/v1"
	require.NoError(t, closed.Close())

	rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"provider-detail"}`))
	}))
	t.Cleanup(rejecting.Close)

	for _, tc := range []struct{ name, base, want string }{
		{"service not running", down, errSpeechUnreachable.Error()},
		{"service rejects", rejecting.URL + "/v1", errSpeechProvider.Error()},
	} {
		a := ttsTestApp(&config.Config{TTS: config.TTSConfig{BaseURL: tc.base, Voice: "alloy"}})
		b := &speechBinding{}
		b.app.Store(a)
		_, err := b.tool(t.TempDir()).Call(t.Context(), json.RawMessage(`{"text":"hello"}`))
		require.Error(t, err, tc.name)
		assert.Contains(t, err.Error(), tc.want, tc.name)
		assert.NotContains(t, err.Error(), "provider-detail", tc.name)
	}
}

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
