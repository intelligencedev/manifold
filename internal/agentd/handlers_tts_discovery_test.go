package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// writeBornModelDir builds the minimum a Supertonic model directory needs to be
// recognized: an onnx/ dir and a voice_styles/ dir holding one file per voice.
func writeBornModelDir(t *testing.T, voices ...string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "onnx"), 0o755))
	styles := filepath.Join(dir, "voice_styles")
	require.NoError(t, os.MkdirAll(styles, 0o755))
	for _, voice := range voices {
		require.NoError(t, os.WriteFile(filepath.Join(styles, voice+".json"), []byte("{}"), 0o644))
	}
	return dir
}

// The voice list is read off disk, so a model dir shipping a different roster
// reports its own names instead of an assumed M1-M5/F1-F5.
func TestInspectBornModelDir_ListsVoicesFromDisk(t *testing.T) {
	t.Parallel()

	dir := writeBornModelDir(t, "M2", "F1", "M1")

	info := inspectBornModelDir(dir)

	require.True(t, info.Ready)
	require.Equal(t, "configured", info.Source)
	require.Equal(t, dir, info.ModelDir)
	require.Equal(t, []string{"F1", "M1", "M2"}, info.Voices, "voices are sorted for a stable dropdown")
	require.Empty(t, info.Problem)
}

// A configured directory that is not a model dir fails at synthesis time with a
// 503 and nothing else; saying so in Settings is the point of this endpoint.
func TestInspectBornModelDir_ExplainsUnusableConfiguredDir(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	info := inspectBornModelDir(dir)

	require.False(t, info.Ready)
	require.Equal(t, "configured", info.Source)
	require.Contains(t, info.Problem, "onnx/ and voice_styles/")
}

// isolateModelDirCandidates points every conventional location at empty temp
// dirs, so discovery tests do not pass or fail on whether the machine running
// them happens to have a real model dir in ~/.cache.
func isolateModelDirCandidates(t *testing.T) {
	t.Helper()
	t.Setenv("SUPERTONIC_MODEL_DIR", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
}

func TestInspectBornModelDir_ProfileOnly(t *testing.T) {
	isolateModelDirCandidates(t)
	t.Setenv("SUPERTONIC_MODEL_DIR", writeBornModelDir(t, "M2"))
	require.False(t, inspectBornModelDir("").Ready)
	dir := managedBornDir()
	root, err := voiceRoot(dir, true)
	require.NoError(t, err)
	defer root.Close()
	for _, sub := range []string{"onnx", "voice_styles"} {
		require.NoError(t, root.Mkdir(sub, 0700))
	}
	require.NoError(t, root.WriteFile("voice_styles/M1.json", []byte("{}"), 0600))
	require.False(t, inspectBornModelDir("").Ready)
	require.NoError(t, writeVoiceMarker(root, bornComplete))
	info := inspectBornModelDir("")

	require.True(t, info.Ready)
	require.Equal(t, "discovered", info.Source)
	require.Equal(t, dir, info.ModelDir)
	require.Equal(t, []string{"M1"}, info.Voices)
}

// A candidate that exists but holds no voices is not a usable model dir, and
// reporting it as discovered would fill the panel with a path that fails.
func TestInspectBornModelDir_SkipsEmptyCandidate(t *testing.T) {
	isolateModelDirCandidates(t)
	t.Setenv("SUPERTONIC_MODEL_DIR", writeBornModelDir(t))

	info := inspectBornModelDir("")

	require.False(t, info.Ready)
	require.Empty(t, info.Source)
	require.Empty(t, info.ModelDir)
}

func TestTTSBornHandler_ServesDiscovery(t *testing.T) {
	dir := writeBornModelDir(t, "M1", "F1")
	a := ttsTestApp(&config.Config{TTS: config.TTSConfig{ModelDir: dir}})

	rec := httptest.NewRecorder()
	a.ttsBornHandler()(rec, httptest.NewRequest(http.MethodGet, "/api/tts/born", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	var info bornModelDirInfo
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &info))
	require.True(t, info.Ready)
	require.Equal(t, []string{"F1", "M1"}, info.Voices)
}

// It reports configuration; it must never be a second way to change it.
func TestTTSBornHandler_RejectsWrites(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{})
	rec := httptest.NewRecorder()
	a.ttsBornHandler()(rec, httptest.NewRequest(http.MethodPost, "/api/tts/born", nil))

	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}
