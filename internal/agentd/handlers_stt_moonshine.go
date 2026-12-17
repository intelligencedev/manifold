package agentd

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/intelligencedev/born/moonshine"
	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/profile"
	"manifold/internal/speechmodels"
)

// Loading and inference share the lock. A failed load can be retried without
// restarting, and a settings change cannot close a model in use. The holder
// also owns the app-managed model downloads so shutdown joins them.
//
// Lock order: mu, then the model manager's own lock.
type moonshineHolder struct {
	mu  sync.Mutex
	dir string
	stt *moonshine.STT

	modelsMu sync.Mutex
	models   *speechmodels.Manager
	closed   bool
	// modelsDir and modelsOptions replace the profile folder and the
	// publisher, for isolated tests.
	modelsDir     string
	modelsOptions speechmodels.Options
}

func (h *moonshineHolder) getLocked(dir string) (*moonshine.STT, error) {
	if h.stt != nil && h.dir == dir {
		return h.stt, nil
	}
	next, err := moonshine.New(dir)
	if err != nil {
		return nil, err
	}
	if h.stt != nil {
		h.stt.Close()
	}
	h.dir, h.stt = dir, next
	return next, nil
}

func (h *moonshineHolder) unloadLocked() {
	if h.stt != nil {
		h.stt.Close()
		h.stt, h.dir = nil, ""
	}
}

func (h *moonshineHolder) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unloadLocked()
	h.modelsMu.Lock()
	defer h.modelsMu.Unlock()
	h.closed = true
	if h.models != nil {
		h.models.Close()
	}
}

// manager creates the model store under the profile on first use, so a
// profile without speech models never creates the folder.
func (h *moonshineHolder) manager() (*speechmodels.Manager, error) {
	h.modelsMu.Lock()
	defer h.modelsMu.Unlock()
	if h.closed {
		return nil, speechmodels.ErrClosed
	}
	if h.models != nil {
		return h.models, nil
	}
	dir := h.modelsDir
	opts := h.modelsOptions
	if dir == "" {
		root, err := profile.Directory()
		if err != nil {
			return nil, speechmodels.ErrStorage
		}
		dir = filepath.Join(root, "speech")
		opts.FreeBytes = freeBytesBelow
	}
	m, err := speechmodels.New(dir, opts)
	if err != nil {
		return nil, err
	}
	h.models = m
	return m, nil
}

// The model folder may not exist yet; measure its nearest existing parent.
func freeBytesBelow(dir string) (uint64, error) {
	for {
		free, err := profile.AvailableBytes(dir)
		parent := filepath.Dir(dir)
		if err == nil || parent == dir {
			return free, err
		}
		dir = parent
	}
}

const moonshineMissing = "Download a Moonshine model in Settings > Speech to text, or choose another transcription engine."

// moonshineModelDir resolves the configured engine to a folder: a legacy
// custom folder when one is saved, otherwise the verified app-managed model.
func (a *app) moonshineModelDir(speech config.STTConfig) (string, error) {
	if dir := strings.TrimSpace(speech.ModelDir); dir != "" {
		return dir, nil
	}
	models, err := a.moonshineSTT.manager()
	if err != nil {
		return "", err
	}
	return models.Path(speech.Model)
}

func (a *app) sttMoonshineResponse(w http.ResponseWriter, r *http.Request, data []byte, speech config.STTConfig) {
	a.moonshineSTT.mu.Lock()
	defer a.moonshineSTT.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	modelDir, err := a.moonshineModelDir(speech)
	if err != nil {
		http.Error(w, moonshineMissing, http.StatusServiceUnavailable)
		return
	}
	audio, err := wavToMono16k(data)
	if err != nil {
		http.Error(w, "bad audio: "+err.Error(), http.StatusBadRequest)
		return
	}
	stt, err := a.moonshineSTT.getLocked(modelDir)
	if err != nil {
		log.Warn().Msg("moonshine_stt_load_failed")
		http.Error(w, "The Moonshine model could not be loaded. Remove and download it again in Settings > Speech to text.", http.StatusServiceUnavailable)
		return
	}
	text, err := stt.Transcribe(audio)
	if err != nil {
		log.Warn().Msg("moonshine_stt_transcribe_failed")
		http.Error(w, "transcription failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
}

type speechModelsView struct {
	Directory string                `json:"directory"`
	Models    []speechmodels.Status `json:"models"`
}

// speechModelsHandler lets Settings list, download, cancel and remove the
// app-managed Moonshine models. Only the desktop window may call it, and it
// never accepts a caller-supplied path.
func (a *app) speechModelsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	models, err := a.moonshineSTT.manager()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, speechmodels.ErrStorage)
		return
	}
	id := r.URL.Query().Get("model")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		_, err = models.Start(id)
	case http.MethodDelete:
		switch r.URL.Query().Get("action") {
		case "cancel":
			_, err = models.Cancel(id)
		case "remove":
			// Unload first so no transcription reads files being deleted.
			a.moonshineSTT.mu.Lock()
			a.moonshineSTT.unloadLocked()
			_, err = models.Remove(id)
			a.moonshineSTT.mu.Unlock()
		default:
			writeError(w, http.StatusBadRequest, errors.New("Choose cancel or remove."))
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	switch {
	case errors.Is(err, speechmodels.ErrUnknownModel):
		writeError(w, http.StatusNotFound, speechmodels.ErrUnknownModel)
		return
	case errors.Is(err, speechmodels.ErrNoSpace):
		writeError(w, http.StatusInsufficientStorage, err)
		return
	case err != nil:
		log.Warn().Msg("speech_model_storage_failed")
		writeError(w, http.StatusConflict, speechmodels.ErrStorage)
		return
	}
	writeJSON(w, http.StatusOK, speechModelsView{Directory: models.Dir(), Models: models.List()})
}

// wavToMono16k decodes a PCM16 RIFF/WAVE payload (any rate, mono or stereo) to
// mono float32 resampled to moonshine.SampleRate via linear interpolation.
func wavToMono16k(b []byte) ([]float32, error) {
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, fmt.Errorf("not a RIFF/WAVE file")
	}
	var rate, channels, bits int
	var pcm []byte
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		sz := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		body := off + 8
		if body+sz > len(b) {
			sz = len(b) - body
		}
		switch id {
		case "fmt ":
			if sz >= 16 {
				channels = int(binary.LittleEndian.Uint16(b[body+2 : body+4]))
				rate = int(binary.LittleEndian.Uint32(b[body+4 : body+8]))
				bits = int(binary.LittleEndian.Uint16(b[body+14 : body+16]))
			}
		case "data":
			pcm = b[body : body+sz]
		}
		off = body + sz + (sz & 1)
	}
	if rate <= 0 || channels <= 0 || pcm == nil {
		return nil, fmt.Errorf("missing fmt/data chunks")
	}
	if bits != 16 {
		return nil, fmt.Errorf("only PCM16 supported, got %d-bit", bits)
	}
	n := len(pcm) / 2 / channels
	mono := make([]float32, n)
	for i := 0; i < n; i++ {
		var sum int
		for c := 0; c < channels; c++ {
			sum += int(int16(binary.LittleEndian.Uint16(pcm[(i*channels+c)*2:])))
		}
		mono[i] = float32(sum) / float32(channels) / 32768.0
	}
	if rate == moonshine.SampleRate || n == 0 {
		return mono, nil
	}
	m := int(int64(n) * moonshine.SampleRate / int64(rate))
	out := make([]float32, m)
	for i := 0; i < m; i++ {
		pos := float64(i) * float64(n-1) / float64(maxInt(m-1, 1))
		lo := int(pos)
		frac := float32(pos - float64(lo))
		hi := lo + 1
		if hi >= n {
			hi = n - 1
		}
		out[i] = mono[lo]*(1-frac) + mono[hi]*frac
	}
	return out, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
