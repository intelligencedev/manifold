package agentd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/tools/tts"
)

// ttsRequest is the playback request.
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

var (
	errSpeechConfig   = tts.UserError("Check the endpoint and speech credential in Settings.")
	errSpeechProvider = tts.UserError("Speech provider rejected the request.")
	// errSpeechUnreachable names the usual failure of a local speech service:
	// it is not running.
	errSpeechUnreachable = tts.UserError("The speech service is not reachable. Start it, or check the endpoint in Settings > Integrations > Text to speech.")
)

// The agent tool and desktop playback share one engine. Only the desktop
// adapter serializes samples into event frames.
func (a *app) ttsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", 405)
			return
		}
		user, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		var req ttsRequest
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req) != nil || strings.TrimSpace(req.Text) == "" {
			http.Error(w, "bad request", 400)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", 500)
			return
		}
		ctx := r.Context()
		stream := speechFrames{write: func(value any) error {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-store")
			return writeSpeechFrame(w, flusher, value)
		}}
		err = a.renderSpeech(ctx, user, req, a.speechConfig(), stream.chunk)
		switch err {
		case errSpeechProvider, errSpeechUnreachable:
			http.Error(w, err.Error(), 502)
		case errSpeechConfig:
			http.Error(w, err.Error(), 503)
		default:
			stream.finish(ctx, err)
		}
	}
}

func (a *app) renderSpeech(ctx context.Context, user int64, req ttsRequest, speech config.TTSConfig, emit func(int, []byte) error) error {
	backend, problem := a.ttsEndpoint(ctx, user, speech)
	if problem != "" {
		return errSpeechConfig
	}
	payload := map[string]any{"input": req.Text, "voice": ttsVoice(req, speech), "response_format": "pcm"}
	if model := strings.TrimSpace(speech.Model); model != "" {
		payload["model"] = model
	}
	if lang := ttsLang(req, speech); lang != "" {
		payload["lang"] = lang
	}
	applyTTSExtraParams(payload, speech.ExtraParams)
	rate := 44100
	if backend.hosted {
		rate = openAIPCMSampleRate
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, rate, err := tts.OpenPCM(ctx, a.httpClient, backend.baseURL, backend.apiKey, payload, rate)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		host := speechHost(backend.baseURL)
		if errors.Is(err, tts.ErrUnreachable) {
			log.Warn().Str("host", host).Msg("speech service unreachable")
			return errSpeechUnreachable
		}
		log.Warn().Str("host", host).Err(err).Msg("speech request failed")
		return errSpeechProvider
	}
	defer body.Close()
	return tts.ReadPCM(ctx, body, rate, emit)
}

type speechFrames struct {
	write        func(any) error
	seq, rate    int
	disconnected bool
}

func (s *speechFrames) chunk(rate int, b []byte) error {
	if s.disconnected {
		return io.ErrClosedPipe
	}
	err := s.write(map[string]any{"type": "tts_chunk", "bytes": len(b), "b64": base64.StdEncoding.EncodeToString(b), "rate": rate, "seq": s.seq})
	if err != nil {
		s.disconnected = true
		return err
	}
	s.rate = rate
	s.seq++
	return nil
}
func (s *speechFrames) finish(ctx context.Context, err error) {
	if s.disconnected || ctx.Err() != nil {
		return
	}
	if err != nil || s.seq == 0 {
		_ = s.write(map[string]any{"type": "error", "error": "Speech stream incomplete."})
		return
	}
	_ = s.write(map[string]any{"type": "done", "rate": s.rate})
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
func (a *app) ttsEndpoint(ctx context.Context, userID int64, speech config.TTSConfig) (ttsBackend, string) {
	configured := strings.TrimSpace(speech.BaseURL)

	configuredKey := a.resolveTTSAPIKey(ctx, userID, speech.APIKeySecret)
	if strings.TrimSpace(speech.APIKeySecret) != "" && (configuredKey == "" || configured == "") {
		return ttsBackend{}, "Choose an available tts.apiKeySecret and speech endpoint."
	}
	if configured != "" && validateSetupEndpoint(config.ProviderDefault{Auth: "optional"}, configured, configuredKey) != nil {
		return ttsBackend{}, "Invalid speech endpoint."
	}
	orchestrator := a.orchestratorSpecialist(ctx, userID)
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

// speechHost names the speech endpoint for logs without path or credentials.
func speechHost(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Host
}
