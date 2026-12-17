package agentd

import (
	"errors"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDesktopSpeechRevision(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	d, keys := profileFixture(t)
	a := &app{singleUser: true, cfg: &config.Config{}, desktopSettings: d}
	handler := desktopauth.Middleware("test", http.HandlerFunc(a.agentdConfigHandler()))
	send := func(body string, code int) string {
		t.Helper()
		req := httptest.NewRequest("PATCH", "/api/config", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "test")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		require.Equal(t, code, w.Code)
		require.NotContains(t, w.Body.String(), "private-token")
		return w.Body.String()
	}
	send(`{"settingsRevision":0,"configPatch":{"stt":{"engine":"openai","baseURL":"https://user:private-token@fixture.invalid"}}}`, 400)
	send(`{"settingsRevision":0,"configPatch":{"tts":{"engine":"openai","extraParams":{"nested":{"api_key":"private-token"}}}}}`, 400)
	send(`{"settingsRevision":0,"configPatch":{"tts":{},"stt":{}}}`, 400)
	send(`{"settingsRevision":0,"configPatch":{"tts":{"engine":"born"}}}`, 400)
	require.Zero(t, d.current.Revision)
	const speech = `{"settingsRevision":0,"configPatch":{"tts":{"engine":"openai","voice":"M2","extraParams":{"seed":42}}}}`
	require.Contains(t, send(speech, 200), `"settingsRevision":1`)
	send(speech, 200)
	require.Equal(t, "M2", a.speechConfig().Voice)
	send(`{"settingsRevision":0,"configPatch":{"stt":{"engine":"openai"}}}`, 409)
	require.Contains(t, send(`{"settingsRevision":1,"configPatch":{"stt":{"engine":"openai","model":"test-transcribe"}}}`, 200), "test-transcribe")
	require.NoError(t, d.commit(2, testPrimary("key", "test")))
	restored := &desktopSettings{dir: d.dir, keys: keys}
	var cfg config.Config
	require.NoError(t, restored.restore(&cfg))
	require.Equal(t, "M2", cfg.TTS.Voice)
	require.Equal(t, float64(42), cfg.TTS.ExtraParams["seed"])
	require.Equal(t, "test-transcribe", cfg.STT.Model)
	_, err := os.Stat(filepath.Join(d.dir, "config.yaml"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestSpeechPublicationSyncFailure(t *testing.T) {
	d, keys := profileFixture(t)
	d.write = func(path string, b []byte) error {
		if err := writeSettingsFile(path, b); err != nil {
			return err
		}
		if filepath.Base(path) == settingsName {
			return errors.New("late sync failure")
		}
		return nil
	}
	err := d.commitPreferences(0, func(doc *settingsDocument) {
		doc.Speech = &config.TTSConfig{Engine: "openai", ExtraParams: map[string]any{"seed": float64(5)}}
	})
	require.NoError(t, err)
	fresh := &desktopSettings{dir: d.dir, keys: keys}
	require.NoError(t, fresh.restore(&config.Config{}))
	require.Equal(t, d.current, fresh.current)
}

func TestLegacyBornSpeechSettingsNormalizeOnLoad(t *testing.T) {
	d, keys := profileFixture(t)
	legacy := settingsDocument{
		Version:     1,
		Revision:    1,
		BeforeSetup: true,
		Speech: &config.TTSConfig{
			Engine:     "born",
			ModelDir:   "/tmp/old-supertonic",
			Voice:      "M1",
			TotalSteps: 6,
			Speed:      1.1,
		},
	}
	require.NoError(t, d.save(settingsName, legacy))
	fresh := &desktopSettings{dir: d.dir, keys: keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "openai", cfg.TTS.Engine)
	require.Empty(t, cfg.TTS.ModelDir)
	require.Zero(t, cfg.TTS.TotalSteps)
	require.Zero(t, cfg.TTS.Speed)
	require.Equal(t, "M1", cfg.TTS.Voice)
}
