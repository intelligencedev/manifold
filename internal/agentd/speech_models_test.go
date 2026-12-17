package agentd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/speechmodels"
)

const speechToken = "synthetic-desktop-token"

// speechModelFixture serves a synthetic model under a real catalog ID so the
// settings validator accepts it. The files are not a loadable model.
func speechModelFixture(t *testing.T, gate chan struct{}) (*app, speechmodels.Model) {
	t.Helper()
	files := map[string][]byte{
		"onnx/encoder_model.onnx":           []byte("synthetic encoder"),
		"onnx/decoder_model.onnx":           []byte("synthetic decoder"),
		"onnx/decoder_with_past_model.onnx": []byte("synthetic decoder with past"),
		"tokenizer.json":                    []byte(`{"model":{"vocab":{}}}`),
	}
	model := speechmodels.Model{ID: "moonshine-tiny", Name: "Synthetic", Repo: "example/moonshine", Revision: "fedcba9876543210fedcba9876543210fedcba98"}
	served := map[string][]byte{}
	for p, b := range files {
		sum := sha256.Sum256(b)
		model.Files = append(model.Files, speechmodels.File{Path: p, Size: int64(len(b)), SHA256: hex.EncodeToString(sum[:])})
		served["/"+model.Repo+"/resolve/"+model.Revision+"/"+p] = b
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		b, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	a := &app{singleUser: true, cfg: &config.Config{}, httpClient: http.DefaultClient}
	a.moonshineSTT.modelsDir = filepath.Join(t.TempDir(), "speech")
	a.moonshineSTT.modelsOptions = speechmodels.Options{Client: srv.Client(), Source: srv.URL, Models: []speechmodels.Model{model}}
	t.Cleanup(a.moonshineSTT.close)
	return a, model
}

func speechModelsCall(t *testing.T, a *app, method, query string) (int, speechModelsView, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/stt/models"+query, nil)
	req.Header.Set(desktopauth.HeaderName, speechToken)
	rec := httptest.NewRecorder()
	desktopauth.Middleware(speechToken, http.HandlerFunc(a.speechModelsHandler)).ServeHTTP(rec, req)
	var view speechModelsView
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
	}
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	return rec.Code, view, rec.Body.String()
}

func waitSpeechModel(t *testing.T, a *app, id string) speechmodels.Status {
	t.Helper()
	models, err := a.moonshineSTT.manager()
	require.NoError(t, err)
	s, err := models.Wait(t.Context(), id)
	require.NoError(t, err)
	return s
}

func TestSpeechModelsDownloadUseAndRemove(t *testing.T) {
	t.Parallel()
	a, model := speechModelFixture(t, nil)

	code, view, _ := speechModelsCall(t, a, http.MethodGet, "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, a.moonshineSTT.modelsDir, view.Directory)
	require.Len(t, view.Models, 1)
	assert.Equal(t, speechmodels.StateMissing, view.Models[0].State)
	_, err := os.Stat(a.moonshineSTT.modelsDir)
	assert.ErrorIs(t, err, os.ErrNotExist, "listing must not create the folder")

	// Without the model, transcription explains how to get it instead of failing silently.
	speech := config.STTConfig{Engine: "moonshine", Model: model.ID}
	a.sttOverride.Store(&speech)
	code, body := transcribe(t, a)
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Contains(t, body, "Download a Moonshine model in Settings")

	code, view, _ = speechModelsCall(t, a, http.MethodPost, "?model="+model.ID)
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, []speechmodels.State{speechmodels.StateDownloading, speechmodels.StateReady}, view.Models[0].State)
	assert.Equal(t, speechmodels.StateReady, waitSpeechModel(t, a, model.ID).State)
	dir, err := a.moonshineModelDir(speech)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(dir, a.moonshineSTT.modelsDir+string(filepath.Separator)))

	// The synthetic files are verified downloads but not a real model, so
	// loading fails with a recovery hint rather than a crash.
	code, body = transcribe(t, a)
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Contains(t, body, "could not be loaded")

	code, view, _ = speechModelsCall(t, a, http.MethodDelete, "?model="+model.ID+"&action=remove")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, speechmodels.StateMissing, view.Models[0].State)
	_, err = os.Stat(dir)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func transcribe(t *testing.T, a *app) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/stt", strings.NewReader(string(syntheticWAV(16000, 1, 160))))
	req.Header.Set("Content-Type", "audio/wav")
	rec := httptest.NewRecorder()
	a.sttHandler()(rec, req)
	return rec.Code, rec.Body.String()
}

func TestSpeechModelsCancel(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	defer close(gate)
	a, model := speechModelFixture(t, gate)
	code, view, _ := speechModelsCall(t, a, http.MethodPost, "?model="+model.ID)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, speechmodels.StateDownloading, view.Models[0].State)
	code, view, _ = speechModelsCall(t, a, http.MethodDelete, "?model="+model.ID+"&action=cancel")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, speechmodels.StateMissing, view.Models[0].State)
	assert.Empty(t, view.Models[0].Error)
	entries, err := os.ReadDir(a.moonshineSTT.modelsDir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestSpeechModelsRejectsInvalidRequests(t *testing.T) {
	t.Parallel()
	a, model := speechModelFixture(t, nil)
	tests := []struct {
		method, query string
		code          int
		body          string
	}{
		{http.MethodPost, "?model=whisper", http.StatusNotFound, "Unknown speech model"},
		{http.MethodDelete, "?model=" + model.ID, http.StatusBadRequest, "Choose cancel or remove"},
		{http.MethodDelete, "?model=" + model.ID + "&action=purge", http.StatusBadRequest, "Choose cancel or remove"},
		{http.MethodPut, "", http.StatusMethodNotAllowed, ""},
	}
	for _, tc := range tests {
		code, _, body := speechModelsCall(t, a, tc.method, tc.query)
		assert.Equal(t, tc.code, code, tc.method+tc.query)
		assert.Contains(t, body, tc.body)
	}

	b, _ := speechModelFixture(t, nil)
	b.moonshineSTT.modelsOptions.FreeBytes = func(string) (uint64, error) { return 1, nil }
	code, _, body := speechModelsCall(t, b, http.MethodPost, "?model="+model.ID)
	assert.Equal(t, http.StatusInsufficientStorage, code)
	assert.Contains(t, body, "Not enough free disk space")
}

func TestSpeechModelsRequireDesktop(t *testing.T) {
	t.Parallel()
	a, model := speechModelFixture(t, nil)
	handler := desktopauth.Middleware(speechToken, http.HandlerFunc(a.speechModelsHandler))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/stt/models?model="+model.ID, nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	req := httptest.NewRequest(http.MethodPost, "/api/stt/models?model="+model.ID, nil)
	req.Header.Set(desktopauth.HeaderName, speechToken)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = httptest.NewRecorder()
	a.speechModelsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/stt/models", nil))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	_, err := os.Stat(a.moonshineSTT.modelsDir)
	assert.ErrorIs(t, err, os.ErrNotExist, "refused requests must not start downloads")
}

func TestSpeechModelsUnavailableAfterShutdown(t *testing.T) {
	t.Parallel()
	a, model := speechModelFixture(t, nil)
	a.moonshineSTT.close()
	code, _, body := speechModelsCall(t, a, http.MethodPost, "?model="+model.ID)
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Contains(t, body, "Cannot write the speech model")
}

func TestMoonshineModelDirPrefersSavedFolder(t *testing.T) {
	t.Parallel()
	a, model := speechModelFixture(t, nil)
	dir, err := a.moonshineModelDir(config.STTConfig{Engine: "moonshine", ModelDir: " /models/custom ", Model: model.ID})
	require.NoError(t, err)
	assert.Equal(t, "/models/custom", dir)
	_, err = a.moonshineModelDir(config.STTConfig{Engine: "moonshine", Model: "unknown"})
	assert.ErrorIs(t, err, speechmodels.ErrUnknownModel)
}

func TestManagedMoonshineSettingsValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		stt   config.STTConfig
		valid bool
	}{
		{"managed default", config.STTConfig{Engine: "moonshine"}, true},
		{"managed tiny", config.STTConfig{Engine: "moonshine", Model: "moonshine-tiny"}, true},
		{"managed base", config.STTConfig{Engine: "moonshine", Model: "moonshine-base"}, true},
		{"unknown managed model", config.STTConfig{Engine: "moonshine", Model: "whisper"}, false},
		{"saved folder keeps loading", config.STTConfig{Engine: "moonshine", ModelDir: "/models/moonshine", Model: "anything"}, true},
		{"relative folder", config.STTConfig{Engine: "moonshine", ModelDir: "models"}, false},
		{"hosted", config.STTConfig{Engine: "openai", Model: "whisper-1"}, true},
	}
	for _, tc := range tests {
		stt := tc.stt
		assert.Equal(t, tc.valid, settingsDocument{Transcription: &stt}.validSpeech(), tc.name)
	}
}

func TestFreeBytesBelowWalksToExistingParent(t *testing.T) {
	t.Parallel()
	free, err := freeBytesBelow(filepath.Join(t.TempDir(), "not", "yet", "created"))
	require.NoError(t, err)
	assert.Positive(t, free)
}

func TestSpeechRoutesAreDesktopOnly(t *testing.T) {
	t.Parallel()
	a := &app{cfg: &config.Config{}, httpClient: http.DefaultClient}
	a.moonshineSTT.modelsDir = filepath.Join(t.TempDir(), "speech")
	mux := newRouter(a)
	routes := []struct{ method, path string }{
		{http.MethodPost, "/stt"},
		{http.MethodPost, "/tts"},
		{http.MethodGet, "/api/tts/settings"},
		{http.MethodGet, "/api/stt/models"},
		{http.MethodGet, "/audio/tmp/tts_00000000-0000-0000-0000-000000000000.wav"},
	}
	for _, rt := range routes {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{"text":"robot"}`)))
		assert.Equal(t, http.StatusForbidden, rec.Code, "unverified "+rt.path)

		req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{"text":"robot"}`))
		req.Header.Set(desktopauth.HeaderName, speechToken)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec = httptest.NewRecorder()
		desktopauth.Middleware(speechToken, mux).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, "cross-site "+rt.path)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/tts/settings", nil)
	req.Header.Set(desktopauth.HeaderName, speechToken)
	rec := httptest.NewRecorder()
	desktopauth.Middleware(speechToken, mux).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"defaultEnabled":false,"streamChunking":"sentence"}`, rec.Body.String())
}

func TestAudioServesOnlySpeechToolFiles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	const name = "tmp/tts_0123abcd-4567-89ab-cdef-0123456789ab.wav"
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "tmp"), 0o700))
	require.NoError(t, os.WriteFile(filepath.FromSlash(name), syntheticWAV(16000, 1, 8), 0o600))
	require.NoError(t, os.WriteFile("secret.txt", []byte("private"), 0o600))
	a := &app{}
	for path, code := range map[string]int{
		"/audio/" + name:                       http.StatusOK,
		"/audio/secret.txt":                    http.StatusNotFound,
		"/audio/../secret.txt":                 http.StatusNotFound,
		"/audio/tmp/tts_x.wav":                 http.StatusNotFound,
		"/audio/" + strings.ToUpper(name):      http.StatusNotFound,
		"/audio/" + name + "/../../secret.txt": http.StatusNotFound,
		"/audio/" + name + ".txt":              http.StatusNotFound,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = path
		rec := httptest.NewRecorder()
		a.audioServeHandler()(rec, req)
		assert.Equal(t, code, rec.Code, path)
		assert.NotContains(t, rec.Body.String(), "private")
	}
	rec := httptest.NewRecorder()
	a.audioServeHandler()(rec, httptest.NewRequest(http.MethodPost, "/audio/"+name, nil))
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

// syntheticWAV returns a PCM16 RIFF file of silence.
func syntheticWAV(rate, channels, frames int) []byte {
	data := frames * channels * 2
	b := make([]byte, 44+data)
	copy(b, "RIFF")
	putLE32(b[4:], uint32(36+data))
	copy(b[8:], "WAVEfmt ")
	putLE32(b[16:], 16)
	b[20], b[22] = 1, byte(channels)
	putLE32(b[24:], uint32(rate))
	putLE32(b[28:], uint32(rate*channels*2))
	b[32], b[34] = byte(channels*2), 16
	copy(b[36:], "data")
	putLE32(b[40:], uint32(data))
	return b
}

func putLE32(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}
