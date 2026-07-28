package agentd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func ttsTestApp(cfg *config.Config) *app {
	return &app{cfg: cfg, httpClient: http.DefaultClient}
}

// An explicit tts.baseURL is a local sidecar: used verbatim, no credential, and
// its own announced sample rate.
func TestTTSEndpoint_PrefersConfiguredSidecar(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{TTS: config.TTSConfig{BaseURL: "http://127.0.0.1:8080/v1"}})
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	baseURL, apiKey, fellBack := a.ttsEndpoint(req)

	require.Equal(t, "http://127.0.0.1:8080/v1", baseURL)
	require.Empty(t, apiKey, "a local sidecar must not receive provider credentials")
	require.False(t, fellBack)
}

// With no tts block, borrow the orchestrator's provider so speech works without
// hand-written YAML that no settings screen exposes.
func TestTTSEndpoint_FallsBackToConfiguredProvider(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "test-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	baseURL, apiKey, fellBack := a.ttsEndpoint(req)

	require.Equal(t, "https://openrouter.ai/api/v1", baseURL)
	require.Equal(t, "test-key", apiKey, "a hosted provider rejects unauthenticated speech requests")
	require.True(t, fellBack)
}

// orchestratorSpecialist supplies a built-in base URL even when nothing is
// configured. Falling back on that would send a fresh install's speech requests
// to api.openai.com, so an absent credential must disable the fallback.
func TestTTSEndpoint_DoesNotBorrowUnconfiguredProvider(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{})
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	baseURL, _, fellBack := a.ttsEndpoint(req)

	require.Empty(t, baseURL, "must not reach a provider the operator never configured")
	require.False(t, fellBack)
}

// The proxy path never sent Authorization, so it could only have worked against
// an unauthenticated endpoint.
func TestTTSHandler_SendsProviderCredential(t *testing.T) {
	t.Parallel()

	var gotAuth, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("X-Sample-Rate", "24000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.BaseURL = upstream.URL + "/v1"
	cfg.LLMClient.OpenAI.APIKey = "secret-key"
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`)).
		WithContext(context.Background())
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "Bearer secret-key", gotAuth)
	require.Equal(t, "/v1/audio/speech", gotPath)
	require.Contains(t, rec.Body.String(), "tts_chunk")
}

// Providers send no X-Sample-Rate for response_format "pcm". Reporting 0 makes
// the client assume the sidecar's 44.1 kHz and play provider audio too fast.
func TestTTSHandler_DefaultsProviderSampleRate(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.BaseURL = upstream.URL + "/v1"
	cfg.LLMClient.OpenAI.APIKey = "secret-key"
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"rate":24000`)
}
