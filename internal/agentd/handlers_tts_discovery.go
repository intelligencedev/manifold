package agentd

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// bornModelDirInfo describes a Supertonic model directory for the settings UI.
// The born engine needs a local path and a voice id, and neither is guessable
// from memory — this is what lets the Text to speech panel fill both in.
type bornModelDirInfo struct {
	// ModelDir is the directory in use, or the best candidate found on disk.
	ModelDir string `json:"modelDir"`
	// Source reports where ModelDir came from: "configured" (tts.modelDir),
	// "discovered" (a conventional location holding a usable model), or "" when
	// nothing was found.
	Source string `json:"source"`
	// Voices are the voice ids the directory actually ships, read from
	// voice_styles/*.json rather than hard-coded, so a model dir with a
	// different roster reports its own.
	Voices []string `json:"voices"`
	// Ready reports whether ModelDir is usable as-is.
	Ready bool `json:"ready"`
	// Problem explains an unusable configured directory (wrong path, missing
	// onnx/ or voice_styles/), which is otherwise only visible as a 503 at
	// synthesis time.
	Problem string `json:"problem,omitempty"`
}

// Only the active profile is searched automatically. External models require
// an explicit selection in Settings.
func bornModelDirCandidates() []string {
	dir := managedBornDir()
	if dir != "" && hasVoiceInstall(dir) {
		return []string{dir}
	}
	return nil
}

// isBornModelDir reports whether dir holds both halves of a Supertonic model:
// the ONNX graphs and the voice styles. Either one alone fails at load time.
func isBornModelDir(dir string) bool {
	for _, sub := range []string{"onnx", "voice_styles"} {
		info, err := os.Stat(filepath.Join(dir, sub))
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// bornVoices lists the voice ids in a model directory. Voices are files —
// voice_styles/<id>.json — so the roster is whatever the operator downloaded,
// not a fixed M1-M5/F1-F5 assumption.
func bornVoices(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, "voice_styles"))
	if err != nil {
		return nil
	}
	voices := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".json") {
			continue
		}
		voices = append(voices, strings.TrimSuffix(name, ".json"))
	}
	slices.Sort(voices)
	return voices
}

// inspectBornModelDir resolves the configured directory, or looks for one, and
// reports what it holds.
func inspectBornModelDir(configured string) bornModelDirInfo {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		info := bornModelDirInfo{ModelDir: configured, Source: "configured"}
		if !filepath.IsAbs(configured) || !isBornModelDir(configured) || filepath.Clean(configured) == managedBornDir() && !hasVoiceInstall(configured) {
			info.Problem = "not a Supertonic model directory: expected onnx/ and voice_styles/ inside " + configured
			return info
		}
		info.Voices = bornVoices(configured)
		info.Ready = len(info.Voices) > 0
		if !info.Ready {
			info.Problem = "no voices found in " + filepath.Join(configured, "voice_styles")
		}
		return info
	}
	for _, candidate := range bornModelDirCandidates() {
		if candidate == "" || !isBornModelDir(candidate) {
			continue
		}
		voices := bornVoices(candidate)
		if len(voices) == 0 {
			continue
		}
		return bornModelDirInfo{
			ModelDir: candidate,
			Source:   "discovered",
			Voices:   voices,
			Ready:    true,
		}
	}
	return bornModelDirInfo{}
}

// ttsBornHandler serves what the Text to speech settings panel needs to
// configure the in-process engine: where a model directory is and which voices
// it ships. Read-only; /config/agentd remains the only writer.
func (a *app) ttsBornHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, inspectBornModelDir(a.speechConfig().ModelDir))
	}
}
