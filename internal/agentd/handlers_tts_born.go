package agentd

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/intelligencedev/born/supertonic"
	"github.com/rs/zerolog/log"

	"manifold/internal/config"
)

// Cache a successful load. Corrected assets can be retried in the same process.
type bornTTSHolder struct {
	mu  sync.Mutex
	dir string
	tts *supertonic.TTS
}

func (h *bornTTSHolder) getLocked(dir string) (*supertonic.TTS, error) {
	if h.tts != nil && h.dir == dir {
		return h.tts, nil
	}
	tts, err := supertonic.New(dir)
	if err == nil {
		if h.tts != nil {
			h.tts.Close()
		}
		h.dir = dir
		h.tts = tts
		log.Info().Str("backend", tts.BackendName()).Str("model_dir", dir).Msg("born_tts_loaded")
	}
	return tts, err
}
func (h *bornTTSHolder) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tts != nil {
		h.tts.Close()
	}
}

// ttsBornResponse serves /tts entirely in-process via the Born Supertonic
// engine (services/born-supertonic-fork), streaming the same SSE tts_chunk
// frames (base64 PCM16 + rate) the sidecar proxy path emits, so clients like
// the Reachy Mini bot cannot tell the engines apart.
func (a *app) ttsBornResponse(w http.ResponseWriter, r *http.Request, req ttsRequest, speech config.TTSConfig) {
	job := a.bornInstaller.prepare(speech.ModelDir, false)
	select {
	case <-r.Context().Done():
		return
	case <-job.done:
	}
	if job.err != nil {
		http.Error(w, job.err.Error(), http.StatusServiceUnavailable)
		return
	}
	modelDir := job.dir
	a.bornTTS.mu.Lock()
	defer a.bornTTS.mu.Unlock()
	tts, err := a.bornTTS.getLocked(modelDir)
	if err != nil {
		log.Warn().Err(err).Str("model_dir", modelDir).Msg("born_tts_load_failed")
		http.Error(w, "born tts engine failed to load: "+err.Error(), http.StatusServiceUnavailable)
		return
	}

	voice := ttsVoice(req, speech)
	if voice == "" {
		voice = "M1"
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

	writeFrame := func(m map[string]any) {
		data, _ := json.Marshal(m)
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(data)
		_, _ = w.Write([]byte("\n\n"))
		flusher.Flush()
	}

	rate := tts.SampleRate()
	seq := 0
	err = tts.SynthesizeStream(req.Text, voice, bornTTSOptions(req, speech),
		func(wav []float32) error {
			if ctxErr := r.Context().Err(); ctxErr != nil {
				return ctxErr // client went away (barge-in); stop synthesizing
			}
			pcm := supertonic.FloatToPCM16(wav)
			// Sub-chunk so no SSE line grows beyond ~43KB of base64: a whole
			// sentence group can be megabytes, and line-based consumers often
			// cap line length (bufio.Scanner defaults to 64KB).
			const frameBytes = 32 * 1024
			for off := 0; off < len(pcm); off += frameBytes {
				end := off + frameBytes
				if end > len(pcm) {
					end = len(pcm)
				}
				writeFrame(map[string]any{
					"type":  "tts_chunk",
					"bytes": end - off,
					"b64":   base64.StdEncoding.EncodeToString(pcm[off:end]),
					"rate":  rate,
					"seq":   seq,
				})
				seq++
			}
			return nil
		})
	if err != nil {
		// Headers are already sent; signal failure in-band and omit the done
		// frame so clients do not mistake a truncated stream for success.
		log.Warn().Err(err).Str("voice", voice).Msg("born_tts_synthesize_failed")
		writeFrame(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	writeFrame(map[string]any{"type": "done", "rate": rate})
}

// bornTTSOptions takes each control from the request when the caller supplied a
// usable value, else from config. Out-of-range values fall through to the
// configured default rather than to the engine's, so a bad request cannot
// silently ignore what the operator set.
func bornTTSOptions(req ttsRequest, cfg config.TTSConfig) supertonic.Options {
	opts := supertonic.Options{Lang: ttsLang(req, cfg)}
	if inBornStepRange(req.TotalSteps) {
		opts.TotalSteps = req.TotalSteps
	} else if inBornStepRange(cfg.TotalSteps) {
		opts.TotalSteps = cfg.TotalSteps
	}
	if inBornSpeedRange(req.Speed) {
		opts.Speed = req.Speed
	} else if inBornSpeedRange(cfg.Speed) {
		opts.Speed = cfg.Speed
	}
	return opts
}

func inBornStepRange(steps int) bool { return steps >= 1 && steps <= 20 }

func inBornSpeedRange(speed float64) bool { return speed >= 0.7 && speed <= 1.6 }
