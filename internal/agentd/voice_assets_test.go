package agentd

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSpeechCannotInstallAssets(t *testing.T) {
	isolateModelDirCandidates(t)
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(503) }))
	defer srv.Close()
	custom := t.TempDir()
	a := &app{cfg: &config.Config{TTS: config.TTSConfig{Engine: "born", ModelDir: custom}}, bornInstaller: bornInstaller{source: srv.URL + "/"}}
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, httptest.NewRequest("POST", "/tts", strings.NewReader(`{"text":"example"}`)))
	require.Equal(t, 503, rec.Code)
	require.Zero(t, calls.Load())
	entries, err := os.ReadDir(custom)
	require.NoError(t, err)
	require.Empty(t, entries)
}
func TestVoiceAssetRejectsTampering(t *testing.T) {
	dir := t.TempDir()
	assets := []bornAsset{{"onnx/model", 5, fmt.Sprintf("%x", sha256.Sum256([]byte("graph")))}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "graph") }))
	defer srv.Close()
	install := func() error {
		return installBornAssets(context.Background(), dir, srv.URL+"/", assets, &bornPreparation{})
	}
	require.NoError(t, install())
	require.NoError(t, os.WriteFile(filepath.Join(dir, "onnx", "model"), []byte("other"), 0600))
	require.Error(t, install())
}
func TestBornInstallerJoinsAndRetries(t *testing.T) {
	isolateModelDirCandidates(t)
	started := make(chan struct{})
	var downloads atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if downloads.Add(1) == 1 {
			close(started)
			<-r.Context().Done()
			return
		}
		http.Error(w, "private-token", 503)
	}))
	defer srv.Close()
	a := &app{singleUser: true, bornInstaller: bornInstaller{source: srv.URL + "/"}}
	defer a.bornInstaller.close()
	handler := desktopauth.Middleware("test", http.HandlerFunc(a.bornPrepareHandler))
	send := func(method, path string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/tts/born/prepare"+path, nil)
		r.Header.Set(desktopauth.HeaderName, "test")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		require.Equal(t, want, rec.Code)
		require.NotContains(t, rec.Body.String(), "private-token")
		require.NotContains(t, rec.Body.String(), srv.URL)
		return rec.Body.String()
	}
	deny := httptest.NewRecorder()
	a.bornPrepareHandler(deny, httptest.NewRequest("POST", "/", nil))
	require.Equal(t, 403, deny.Code)
	require.Contains(t, send("GET", "", 200), "idle")
	send("POST", "", 200)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no download")
	}
	first := a.bornInstaller.job
	require.Contains(t, send("POST", "", 200), "downloading")
	require.Same(t, first, a.bornInstaller.job)
	require.Contains(t, send("DELETE", "?action=cancel", 200), "idle")
	require.ErrorIs(t, first.err, context.Canceled)
	send("POST", "", 200)
	<-a.bornInstaller.job.done
	require.Contains(t, send("GET", "", 200), "failed")
	send("POST", "", 200)
	<-a.bornInstaller.job.done
	require.EqualValues(t, 3, downloads.Load())
	send("DELETE", "?action=remove", 200)
	a.bornInstaller.close()
	send("POST", "", 503)
}
func TestManagedVoiceRemoval(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	user := filepath.Join(other, "mine.json")
	require.NoError(t, os.WriteFile(user, []byte("{}"), 0600))
	assets := []bornAsset{{"voice_styles/mine.json", 2, ""}}
	require.Error(t, removeBornAssets(other, assets))
	root, err := voiceRoot(dir, true)
	require.NoError(t, err)
	root.Close()
	if err := os.Symlink(other, filepath.Join(dir, "voice_styles")); err != nil {
		t.Skip("symlink unavailable")
	}
	require.Error(t, removeBornAssets(dir, assets))
	require.FileExists(t, user)
}

func TestManagedVoiceLive(t *testing.T) {
	if os.Getenv("MANIFOLD_VOICE_INSTALL_TEST") != "1" {
		t.Skip("requires model download")
	}
	isolateModelDirCandidates(t)
	dir := managedBornDir()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	progress := &bornPreparation{}
	if err := installBornAssets(ctx, dir, bornModelURL, bornAssets, progress); err != nil {
		// Do not print a signed download URL if the transport failed.
		t.Fatalf("model install failed at %d bytes (%T)", progress.received.Load(), err)
	}
	require.True(t, inspectBornModelDir("").Ready)
	require.NoError(t, verifyVoiceInstall(ctx, dir))
	t.Setenv("SUPERTONIC_MODEL_DIR", dir)
	t.Run("synthesis", TestTTSBornEngineLive)
	a := ttsTestApp(&config.Config{TTS: config.TTSConfig{Engine: "born", Voice: "M1"}})
	defer a.bornTTS.close()
	binding := &speechBinding{}
	binding.app.Store(a)
	out := t.TempDir()
	result, err := binding.tool(out).Call(ctx, []byte(`{"text":"Manifold test."}`))
	require.NoError(t, err)
	audio, err := os.ReadFile(filepath.Join(out, result.(map[string]any)["file_path"].(string)))
	require.NoError(t, err)
	require.Greater(t, len(audio), 44)
	require.Equal(t, "RIFF", string(audio[:4]))
	require.EqualValues(t, 44100, binary.LittleEndian.Uint32(audio[24:]))
	unknown := httptest.NewRecorder()
	a.ttsHandler()(unknown, httptest.NewRequest("POST", "/tts", strings.NewReader(`{"text":"test","voice":"absent"}`)))
	require.Equal(t, 422, unknown.Code)
	a.bornTTS.close()
	require.NoError(t, removeBornAssets(dir, bornAssets))
	require.False(t, inspectBornModelDir("").Ready)
}
