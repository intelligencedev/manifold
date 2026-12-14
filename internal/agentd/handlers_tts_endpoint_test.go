package agentd

import (
	"context"
	"encoding/json"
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

// A loopback tts.baseURL is a local sidecar: used verbatim, no credential, and
// its own announced sample rate.
func TestTTSEndpoint_PrefersConfiguredSidecar(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "http://127.0.0.1:8080/v1"}}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.APIKey = "provider-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, problem)
	require.Equal(t, "http://127.0.0.1:8080/v1", backend.baseURL)
	require.Empty(t, backend.apiKey, "a local sidecar must not receive provider credentials")
	require.False(t, backend.hosted)
}

// A compose service name is a sidecar too; it cannot resolve on the internet,
// so treating it as hosted would refuse a working deployment.
func TestTTSEndpoint_TreatsContainerHostnameAsSidecar(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "http://supertonic:8892/v1"}}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.APIKey = "provider-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, problem)
	require.Equal(t, "http://supertonic:8892/v1", backend.baseURL)
	require.Empty(t, backend.apiKey)
	require.False(t, backend.hosted)
}

// The reported failure: tts.baseURL pointed at OpenRouter and the proxy sent no
// Authorization at all, so OpenRouter answered 401 "No cookie auth credentials
// found". The orchestrator already holds a key for that same host.
func TestTTSEndpoint_BorrowsProviderKeyForSameHostedHost(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "https://openrouter.ai/api/v1"}}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "test-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, problem)
	require.Equal(t, "https://openrouter.ai/api/v1", backend.baseURL)
	require.Equal(t, "test-key", backend.apiKey)
	require.True(t, backend.hosted)
}

// A named secret is the credential the Settings picker writes; it resolves
// per request, so rotating the secret needs no restart.
func TestTTSEndpoint_ResolvesAPIKeySecret(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL:      "https://api.openai.com/v1",
		APIKeySecret: "tts-secret",
	}}
	a := ttsTestApp(cfg)
	a.namedSecretsStore = newTestSecretsStore(t, "tts-secret", "resolved-key")
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, problem)
	require.Equal(t, "resolved-key", backend.apiKey)
	require.True(t, backend.hosted)
}

// A selection pointing at a deleted secret leaves the endpoint with no
// credential. There is no inline fallback to hide behind, so the request is
// refused with a message naming the fix rather than sent anonymously.
func TestTTSEndpoint_RefusesWhenSelectedSecretIsMissing(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL:      "https://api.openai.com/v1",
		APIKeySecret: "deleted",
	}}
	a := ttsTestApp(cfg)
	a.namedSecretsStore = newTestSecretsStore(t, "other", "value")
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, backend.baseURL)
	require.Contains(t, problem, "tts.apiKeySecret")
}

// The TTS credential wins over the orchestrator's, and is what makes a hosted
// backend on a different host than the chat provider usable.
func TestTTSEndpoint_PrefersConfiguredKey(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL:      "https://api.openai.com/v1",
		APIKeySecret: "tts-secret",
	}}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "chat-key"
	a := ttsTestApp(cfg)
	a.namedSecretsStore = newTestSecretsStore(t, "tts-secret", "tts-key")
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, problem)
	require.Equal(t, "tts-key", backend.apiKey)
	require.True(t, backend.hosted)
}

// The chat provider's key is not valid at an unrelated host and must not be
// sent there. Refusing beats an anonymous request the user sees as an opaque
// 502 carrying someone else's 401.
func TestTTSEndpoint_RefusesUncredentialedHostedBackend(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "https://api.openai.com/v1"}}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "chat-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, backend.baseURL)
	require.Contains(t, problem, "tts.apiKeySecret")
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

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, problem)
	require.Equal(t, "https://openrouter.ai/api/v1", backend.baseURL)
	require.Equal(t, "test-key", backend.apiKey, "a hosted provider rejects unauthenticated speech requests")
	require.True(t, backend.hosted)
}

// orchestratorSpecialist supplies a built-in base URL even when nothing is
// configured. Falling back on that would send a fresh install's speech requests
// to api.openai.com, so an absent credential must disable the fallback.
func TestTTSEndpoint_DoesNotBorrowUnconfiguredProvider(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{})
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req.Context(), systemUserID, a.speechConfig())

	require.Empty(t, backend.baseURL, "must not reach a provider the operator never configured")
	require.Contains(t, problem, "tts not configured")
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

// End to end over the configured-baseURL path, which used to send no
// Authorization header at all.
func TestTTSHandler_CredentialsConfiguredHostedBaseURL(t *testing.T) {
	t.Parallel()

	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	// httptest listens on loopback, which ttsEndpoint reads as a sidecar, so
	// the credential has to come from an explicit tts.apiKeySecret here.
	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL:      upstream.URL + "/v1",
		APIKeySecret: "tts-secret",
	}}
	a := ttsTestApp(cfg)
	a.namedSecretsStore = newTestSecretsStore(t, "tts-secret", "tts-key")

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "Bearer tts-key", gotAuth)
}

// Voice and language are server config now, so a client that sends neither —
// which is every browser client after the Browser TTS panel was removed — must
// still get the operator's choices.
func TestTTSHandler_AppliesConfiguredVoiceAndLang(t *testing.T) {
	t.Parallel()

	var got map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL:    upstream.URL + "/v1",
		Voice:      "serena",
		Lang:       "ko",
		TotalSteps: 8,
		Speed:      1.2,
	}}
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "serena", got["voice"])
	require.Equal(t, "ko", got["lang"])
	// Diffusion controls are born-engine parameters; no OpenAI-compatible
	// /audio/speech accepts them, so they must not be forwarded.
	require.NotContains(t, got, "totalSteps")
	require.NotContains(t, got, "speed")
}

// An explicit request value still wins: /tts is also the Reachy Mini bot's
// endpoint, and it picks its own voice per utterance.
func TestTTSHandler_RequestVoiceOverridesConfig(t *testing.T) {
	t.Parallel()

	var got map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01"))
	}))
	defer upstream.Close()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL: upstream.URL + "/v1",
		Voice:   "serena",
		Lang:    "ko",
	}}
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts",
		strings.NewReader(`{"text":"hello","voice":"aiden","lang":"en"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "aiden", got["voice"])
	require.Equal(t, "en", got["lang"])
}

// The born engine takes each control from the request when usable, else from
// config. An out-of-range request value must fall through to the operator's
// setting rather than to the engine's own default.
func TestBornTTSOptions_FallsBackToConfig(t *testing.T) {
	t.Parallel()

	cfg := config.TTSConfig{Lang: "ko", TotalSteps: 7, Speed: 1.3}

	opts := bornTTSOptions(ttsRequest{}, cfg)
	require.Equal(t, "ko", opts.Lang)
	require.Equal(t, 7, opts.TotalSteps)
	require.InDelta(t, 1.3, opts.Speed, 1e-9)

	opts = bornTTSOptions(ttsRequest{Lang: "en", TotalSteps: 3, Speed: 0.9}, cfg)
	require.Equal(t, "en", opts.Lang)
	require.Equal(t, 3, opts.TotalSteps)
	require.InDelta(t, 0.9, opts.Speed, 1e-9)

	opts = bornTTSOptions(ttsRequest{TotalSteps: 99, Speed: 42}, cfg)
	require.Equal(t, 7, opts.TotalSteps, "an out-of-range request must not discard the configured value")
	require.InDelta(t, 1.3, opts.Speed, 1e-9)
}

// The browser cannot infer whether new conversations should speak; it is the
// one TTS setting the client reads back from the server.
func TestTTSSettingsHandler_PublishesDefaultEnabled(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{TTS: config.TTSConfig{DefaultEnabled: true}})
	rec := httptest.NewRecorder()
	a.ttsSettingsHandler()(rec, httptest.NewRequest(http.MethodGet, "/api/tts/settings", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, true, body["defaultEnabled"])
}

// It publishes settings; it must never be a second way to change them.
func TestTTSSettingsHandler_RejectsWrites(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{})
	rec := httptest.NewRecorder()
	a.ttsSettingsHandler()(rec, httptest.NewRequest(http.MethodPost, "/api/tts/settings", nil))

	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

// Self-hosted OpenAI-compatible speech servers take sampling controls OpenAI's
// own API does not (cfg, seed, ...). They pass through with their JSON types
// intact, since a server that wants an integer seed will reject "42".
func TestTTSHandler_ForwardsExtraParams(t *testing.T) {
	t.Parallel()

	var got map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01"))
	}))
	defer upstream.Close()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL: upstream.URL + "/v1",
		Voice:   "serena",
		ExtraParams: map[string]any{
			"cfg":         1.3,
			"seed":        42,
			"temperature": 0.8,
			"speed":       1.1,
		},
	}}
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.InDelta(t, 1.3, got["cfg"], 1e-9)
	require.InDelta(t, 42, got["seed"], 1e-9)
	require.InDelta(t, 0.8, got["temperature"], 1e-9)
	require.InDelta(t, 1.1, got["speed"], 1e-9)
	require.Equal(t, "serena", got["voice"], "managed fields still come from their own settings")
}

// response_format is the one that would fail silently: the handler re-frames raw
// PCM16, so anything else would be base64'd through as noise rather than error.
func TestApplyTTSExtraParams_CannotOverrideManagedFields(t *testing.T) {
	t.Parallel()

	payload := map[string]any{
		"input":           "hello",
		"voice":           "serena",
		"response_format": "pcm",
		"model":           "tts-1",
	}
	applyTTSExtraParams(payload, map[string]any{
		"response_format": "mp3",
		"Voice":           "someone-else",
		"model":           "other",
		"":                "ignored",
		"cfg":             1.3,
	})

	require.Equal(t, "pcm", payload["response_format"])
	require.Equal(t, "serena", payload["voice"])
	require.Equal(t, "tts-1", payload["model"])
	require.NotContains(t, payload, "")
	require.InDelta(t, 1.3, payload["cfg"], 1e-9)
}

// Chunking is a client behavior but server-side configuration, so the settings
// endpoint is where a client learns it.
func TestTTSSettingsHandler_PublishesStreamChunking(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ configured, want string }{
		{"", "sentence"},
		{"message", "message"},
		{"MESSAGE", "message"},
		{"sentence", "sentence"},
		// Anything unrecognized must not hold speech back waiting for a mode
		// the server does not implement.
		{"paragraph", "sentence"},
	} {
		a := ttsTestApp(&config.Config{TTS: config.TTSConfig{StreamChunking: test.configured}})
		rec := httptest.NewRecorder()
		a.ttsSettingsHandler()(rec, httptest.NewRequest(http.MethodGet, "/api/tts/settings", nil))

		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, test.want, body["streamChunking"], "configured %q", test.configured)
	}
}
