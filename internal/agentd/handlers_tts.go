package agentd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
)

// ttsRequest is the robot-facing /tts payload.
type ttsRequest struct {
	Text       string  `json:"text"`
	Voice      string  `json:"voice"`
	Lang       string  `json:"lang"`
	TotalSteps int     `json:"totalSteps"`
	Speed      float64 `json:"speed"`
	SessionID  string  `json:"sessionId"`
}

func (a *app) speechConfig() config.TTSConfig {
	if saved := a.ttsOverride.Load(); saved != nil {
		return *saved
	}
	return a.cfg.TTS
}

// ttsHandler renders speech for the given text via the configured TTS backend
// (a host-side Supertonic sidecar when tts.engine=supertonic) and relays the
// audio to the caller as an SSE stream of tts_chunk frames carrying base64
// PCM16, followed by a terminal done frame. This is the endpoint the Reachy
// Mini bot calls; it decodes the frames and plays them on the robot's speaker.
func (a *app) ttsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req ttsRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		speech := a.speechConfig()
		// In-process pure-Go engine: no sidecar, no proxy.
		if strings.EqualFold(strings.TrimSpace(speech.Engine), "born") {
			a.ttsBornResponse(w, r, req, speech)
			return
		}

		// A configured baseURL wins; otherwise fall back to the orchestrator's
		// OpenAI-compatible provider, matching how /stt resolves its endpoint.
		// Without that fallback, TTS was unusable unless an operator hand-wrote
		// a tts block that no UI exposes.
		backend, problem := a.ttsEndpoint(r, speech)
		if problem != "" {
			log.Warn().Str("reason", problem).Msg("tts_not_configured")
			http.Error(w, problem, http.StatusServiceUnavailable)
			return
		}

		payload := map[string]any{
			"input":           req.Text,
			"voice":           ttsVoice(req, speech),
			"response_format": "pcm",
		}
		if model := strings.TrimSpace(speech.Model); model != "" {
			payload["model"] = model
		}
		if lang := ttsLang(req, speech); lang != "" {
			payload["lang"] = lang
		}
		// totalSteps is deliberately absent: it is a born diffusion control with
		// no counterpart here. speed is absent too, though OpenAI does accept
		// it, because tts.speed is presented as a born setting — send it (or
		// cfg, seed, temperature, ...) through extraParams, which is the only
		// thing that knows what this particular backend takes.
		applyTTSExtraParams(payload, speech.ExtraParams)
		bodyBytes, _ := json.Marshal(payload)

		reqURL := strings.TrimRight(backend.baseURL, "/") + "/audio/speech"
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()

		outReq, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(bodyBytes))
		if err != nil {
			http.Error(w, "request error", http.StatusInternalServerError)
			return
		}
		outReq.Header.Set("Content-Type", "application/json")
		// Local sidecars need no credential; a hosted provider rejects the call
		// with 401 without one. This header was missing entirely, so the proxy
		// path could only ever have worked against an unauthenticated endpoint.
		if backend.apiKey != "" {
			outReq.Header.Set("Authorization", "Bearer "+backend.apiKey)
		}

		resp, err := a.speechRequest(outReq)
		if err != nil {
			log.Warn().Err(err).Str("endpoint", reqURL).Msg("tts_request_failed")
			http.Error(w, "tts request failed", http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			log.Warn().Int("status", resp.StatusCode).Msg("tts_backend_error")
			http.Error(w, "Speech provider rejected the request.", 502)
			return
		}
		rate := 44100
		if backend.hosted {
			rate = openAIPCMSampleRate
		}
		if v := resp.Header.Get("X-Sample-Rate"); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 8000 || n > 192000 {
				http.Error(w, "Invalid speech sample rate.", 502)
				return
			}
			rate = n
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)

		streamPCM(ctx, resp.Body, rate, func(value any) error { return writeSpeechFrame(w, flusher, value) })
	}
}

// ttsManagedPayloadKeys are set from dedicated config fields or fixed by the
// response contract, so an extra param must never overwrite one. response_format
// matters most: the handler re-frames raw PCM16, and any other format would be
// base64'd straight through as noise.
var ttsManagedPayloadKeys = map[string]struct{}{
	"input":           {},
	"voice":           {},
	"response_format": {},
	"model":           {},
	"lang":            {},
}

// applyTTSExtraParams merges operator-supplied request fields into the speech
// payload. Values pass through untouched: what a backend accepts, and what type
// it wants, is the backend's business.
func applyTTSExtraParams(payload map[string]any, extra map[string]any) {
	for key, value := range extra {
		name := strings.TrimSpace(key)
		if name == "" {
			continue
		}
		if _, managed := ttsManagedPayloadKeys[strings.ToLower(name)]; managed {
			log.Warn().Str("param", name).Msg("tts_extra_param_ignored")
			continue
		}
		payload[name] = value
	}
}

// TTS chunking modes. Only the client acts on these; the server publishes the
// setting because it is server-side configuration like everything else in tts.
const (
	ttsChunkPerSentence = "sentence"
	ttsChunkPerMessage  = "message"
)

// ttsStreamChunking normalizes the configured mode. Anything unrecognized falls
// back to per-sentence, which is the lower-latency behavior every backend
// supports rather than a mode that would hold speech back unexpectedly.
func ttsStreamChunking(cfg config.TTSConfig) string {
	if strings.EqualFold(strings.TrimSpace(cfg.StreamChunking), ttsChunkPerMessage) {
		return ttsChunkPerMessage
	}
	return ttsChunkPerSentence
}

// ttsVoice resolves the voice for a request: an explicit one from the caller,
// else the configured default. Settings > Integrations > Text to speech is the
// only place a voice is chosen now, so a client that sends none is the norm
// rather than the exception.
func ttsVoice(req ttsRequest, cfg config.TTSConfig) string {
	if voice := strings.TrimSpace(req.Voice); voice != "" {
		return voice
	}
	return strings.TrimSpace(cfg.Voice)
}

// ttsLang resolves the language the same way.
func ttsLang(req ttsRequest, cfg config.TTSConfig) string {
	if lang := strings.TrimSpace(req.Lang); lang != "" {
		return lang
	}
	return strings.TrimSpace(cfg.Lang)
}

// ttsSettingsHandler publishes the TTS settings a browser client needs but
// cannot infer. Everything else about speech is server-side now, so this is
// deliberately not a second editing surface: it is read-only, and the config
// endpoint remains the only writer.
func (a *app) ttsSettingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		speech := a.speechConfig()
		writeJSON(w, http.StatusOK, map[string]any{
			"defaultEnabled": speech.DefaultEnabled,
			"streamChunking": ttsStreamChunking(speech),
		})
	}
}

// openAIPCMSampleRate is the rate OpenAI-compatible providers emit for
// response_format "pcm". They send no X-Sample-Rate header to describe it.
const openAIPCMSampleRate = 24000

// ttsBackend is the resolved speech endpoint for a proxied /tts request.
type ttsBackend struct {
	baseURL string
	apiKey  string
	// hosted marks a remote OpenAI-compatible provider rather than a local
	// sidecar. Hosted providers require a credential and announce no sample
	// rate, so both defaults hang off this flag.
	hosted bool
}

// ttsEndpoint resolves the speech backend: an explicitly configured
// tts.baseURL, or failing that the orchestrator's OpenAI-compatible provider.
//
// A non-empty problem is an operator-facing reason the request must not be sent
// at all. Firing it anyway is worse than refusing: a hosted endpoint answers an
// anonymous request with its own 401, which reaches the user as an opaque 502
// from a backend they did not know was being called without a key.
func (a *app) ttsEndpoint(r *http.Request, speech config.TTSConfig) (ttsBackend, string) {
	configured := strings.TrimSpace(speech.BaseURL)

	// Single-user desktop runs have no authenticated principal; the orchestrator
	// overlay for user 0 is the right card there, so an error is not fatal.
	userID, _ := a.requireUserID(r)
	configuredKey := a.resolveTTSAPIKey(r.Context(), userID, speech.APIKeySecret)
	if strings.TrimSpace(speech.APIKeySecret) != "" && (configuredKey == "" || configured == "") {
		return ttsBackend{}, "Choose an available tts.apiKeySecret and speech endpoint."
	}
	if configured != "" && validateSetupEndpoint(config.ProviderDefault{Auth: "optional"}, configured, configuredKey) != nil {
		return ttsBackend{}, "Invalid speech endpoint."
	}
	orchestrator := a.orchestratorSpecialist(r.Context(), userID)
	providerBase := strings.TrimSpace(orchestrator.BaseURL)
	providerKey := strings.TrimSpace(orchestrator.APIKey)

	if configured == "" {
		// Require a credential before borrowing the provider. orchestratorSpecialist
		// fills in a built-in base URL even when nothing is configured, so without
		// this an install with no provider set up would fire speech requests at
		// api.openai.com. An unauthenticated local engine needs an explicit
		// tts.baseURL, which this message asks for.
		if providerBase == "" || providerKey == "" || validateSetupEndpoint(config.ProviderDefault{}, providerBase, providerKey) != nil {
			return ttsBackend{}, "tts not configured: set tts.baseURL or tts.engine"
		}
		return ttsBackend{baseURL: providerBase, apiKey: providerKey, hosted: true}, ""
	}

	// A selected tts.apiKeySecret is the operator saying what this endpoint wants.
	if configuredKey != "" {
		return ttsBackend{baseURL: configured, apiKey: configuredKey, hosted: !isLocalTTSHost(configured)}, ""
	}
	// A sidecar authenticates nothing, and must never be handed the provider's key.
	if isLocalTTSHost(configured) {
		return ttsBackend{baseURL: configured}, ""
	}
	// A hosted endpoint always needs a credential. Borrowing the orchestrator's
	// is only right when it is the same host — pointing tts.baseURL at
	// OpenRouter while the orchestrator already talks to OpenRouter is the
	// common setup, and that key would both fail and leak anywhere else.
	if providerKey != "" && sameSpeechEndpoint(configured, providerBase) {
		return ttsBackend{baseURL: configured, apiKey: providerKey, hosted: true}, ""
	}
	return ttsBackend{}, "tts backend " + configured + " needs a credential: set tts.apiKeySecret"
}

// isLocalTTSHost reports whether a base URL names a sidecar rather than a hosted
// provider: loopback, a private or link-local address, or a name that cannot
// resolve on the public internet (a container/compose service, a .local or
// .internal name). Those endpoints authenticate nothing; everything else
// rejects an anonymous request.
func isLocalTTSHost(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	// A single-label name is a container or LAN hostname, never a public one.
	return !strings.Contains(host, ".")
}

// Only share the primary credential with the same origin and base path.
func sameSpeechEndpoint(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/") && validateSetupEndpoint(config.ProviderDefault{}, a, "") == nil
}

// Spoken text and microphone data must never follow redirects.
func (a *app) speechRequest(req *http.Request) (*http.Response, error) {
	client := *a.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client.Do(req)
}

func writeSpeechFrame(w http.ResponseWriter, flusher http.Flusher, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

// An HTTP read can split a 16-bit sample anywhere. Hold at most one byte
// across reads. Never follow cancellation or a partial response with done.
func streamPCM(ctx context.Context, body io.Reader, rate int, write func(any) error) {
	buf := make([]byte, 16*1024)
	carry, seq := 0, 0
	for ctx.Err() == nil {
		n, err := body.Read(buf[carry:])
		if ctx.Err() != nil {
			return
		}
		n += carry
		size := n &^ 1
		if size > 0 {
			if write(map[string]any{"type": "tts_chunk", "bytes": size, "b64": base64.StdEncoding.EncodeToString(buf[:size]), "rate": rate, "seq": seq}) != nil {
				return
			}
			seq++
		}
		carry = n - size
		if carry > 0 {
			buf[0] = buf[size]
		}
		if err != nil {
			if err == io.EOF && carry == 0 && seq > 0 {
				_ = write(map[string]any{"type": "done", "rate": rate})
			} else {
				_ = write(map[string]any{"type": "error", "error": "Speech stream incomplete."})
			}
			return
		}
	}
}
