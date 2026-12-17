package agentd

import (
	"bytes"
	"encoding/json"
	"errors"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/observability"
	"manifold/internal/speechmodels"
	"net/http"
	"path/filepath"
	"strings"
)

func (a *app) transcriptionConfig() config.STTConfig {
	if saved := a.sttOverride.Load(); saved != nil {
		return *saved
	}
	return a.cfg.STT
}

func validSpeechDestination(base, secret, path string) bool {
	return len(path) <= 4096 && !strings.ContainsAny(path, "\x00\r\n") && (path == "" || filepath.IsAbs(path)) && validCredentialDestination(base, secret)
}

func validCredentialDestination(base, secret string) bool {
	if len(base) > 2048 || len(secret) > 256 || strings.ContainsAny(secret, "\x00\r\n") || strings.TrimSpace(secret) != secret {
		return false
	}
	if base == "" {
		return secret == ""
	}
	return validateSetupEndpoint(config.ProviderDefault{}, base, secret) == nil
}

func (doc settingsDocument) validSpeech() bool {
	if s := doc.Transcription; s != nil {
		if s.Engine != "moonshine" && s.Engine != "openai" || !validSpeechDestination(s.BaseURL, s.APIKeySecret, s.ModelDir) || len(s.Model) > 256 {
			return false
		}
		// Moonshine runs on the device: either an app-managed model, chosen
		// by ID, or a folder saved before models were managed. Saved profiles
		// are validated on load, so this rule may only ever be relaxed.
		if _, managed := speechmodels.Lookup(s.Model); s.Engine == "moonshine" && s.ModelDir == "" && !managed {
			return false
		}
	}
	if s := doc.Speech; s != nil {
		if s.Engine != "openai" ||
			!validSpeechDestination(s.BaseURL, s.APIKeySecret, "") || len(s.Voice)+len(s.Model)+len(s.Lang) > 1024 ||
			s.StreamChunking != "" && s.StreamChunking != ttsChunkPerMessage && s.StreamChunking != ttsChunkPerSentence {
			return false
		}
		if len(s.ExtraParams) > 0 {
			plain, err := json.Marshal(s.ExtraParams)
			redacted, _ := json.Marshal(observability.RedactValue(s.ExtraParams))
			if err != nil || !bytes.Equal(plain, redacted) {
				return false
			}
		}
	}
	return true
}

// The caller holds settingsMu. Publish an immutable engine snapshot only after
// the revision is durable so an in-flight transcription keeps its destination.
func (a *app) saveSpeech(w http.ResponseWriter, r *http.Request, group string, patch any, revision uint64) {
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", 403)
		return
	}
	raw, err := json.Marshal(patch)
	if err != nil || len(raw) > 64<<10 || len(raw) == 0 || raw[0] != '{' {
		writeError(w, 400, errSetupInvalid)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	next := a.desktopSettings.current
	if group == "tts" {
		next.Speech = new(config.TTSConfig)
		err = dec.Decode(next.Speech)
		if err == nil && strings.TrimSpace(next.Speech.Engine) == "" {
			next.Speech.Engine = "openai"
		}
	} else {
		next.Transcription = new(config.STTConfig)
		err = dec.Decode(next.Transcription)
	}
	if err != nil || !next.validSpeech() {
		writeError(w, 400, errors.New("Check the speech engine, endpoint, model folder and credential reference."))
		return
	}
	err = a.desktopSettings.commitPreferences(revision, func(doc *settingsDocument) {
		doc.Speech = next.Speech
		doc.Transcription = next.Transcription
	})
	if errors.Is(err, errStaleRevision) {
		writeError(w, 409, err)
		return
	}
	if err != nil {
		writeError(w, 500, errors.New("Could not save speech preferences."))
		return
	}
	if group == "tts" {
		a.ttsOverride.Store(next.Speech)
	} else {
		a.sttOverride.Store(next.Transcription)
	}
	writeJSON(w, http.StatusOK, a.currentAgentdSettings())
}
