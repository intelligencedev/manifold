package agentd

import (
	"context"
	"slices"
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
		log.Info().Str("backend", tts.BackendName()).Msg("born_tts_loaded")
	}
	return tts, err
}
func (h *bornTTSHolder) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tts != nil {
		h.tts.Close()
		h.tts = nil
	}
}

func (a *app) renderBorn(ctx context.Context, req ttsRequest, speech config.TTSConfig, emit func(int, []byte) error) error {
	a.bornInstaller.mu.Lock()
	info := inspectBornModelDir(speech.ModelDir)
	if a.bornInstaller.closed || !info.Ready {
		a.bornInstaller.mu.Unlock()
		return errVoiceAssets
	}
	modelDir := info.ModelDir
	a.bornTTS.mu.Lock()
	a.bornInstaller.mu.Unlock()
	defer a.bornTTS.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	voice := ttsVoice(req, speech)
	if voice == "" {
		voice = "M1"
	}
	if !slices.Contains(info.Voices, voice) {
		return errUnknownVoice
	}
	if modelDir == managedBornDir() && (a.bornTTS.tts == nil || a.bornTTS.dir != modelDir) {
		if err := verifyVoiceInstall(ctx, modelDir); err != nil {
			return errVoiceAssets
		}
	}
	engine, err := a.bornTTS.getLocked(modelDir)
	if err != nil {
		return errVoiceAssets
	}
	rate := engine.SampleRate()
	return engine.SynthesizeStream(req.Text, voice, bornTTSOptions(req, speech), func(wav []float32) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		pcm := supertonic.FloatToPCM16(wav)
		// Limit each encoded event to less than a 64 KiB line.
		const limit = 32 << 10
		for len(pcm) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := min(len(pcm), limit)
			if err := emit(rate, pcm[:n]); err != nil {
				return err
			}
			pcm = pcm[n:]
		}
		return nil
	})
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
