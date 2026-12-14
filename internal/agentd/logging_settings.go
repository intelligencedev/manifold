package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/rs/zerolog"

	"manifold/internal/desktopauth"
)

type loggingStatus struct {
	Revision uint64 `json:"revision"`
	Level    string `json:"level"`
}

func validLogLevel(level string) bool {
	switch level {
	case "trace", "debug", "info", "warn", "error":
		return true
	}
	return false
}

func (a *app) loggingSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := a.desktopSettings
	if !a.singleUser || d == nil || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	var input struct {
		Revision *uint64 `json:"revision"`
		Level    string  `json:"level"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || !validLogLevel(input.Level) {
			writeError(w, 400, errSetupInvalid)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if input.Revision != nil {
		level, err := zerolog.ParseLevel(input.Level)
		if err != nil {
			writeError(w, 400, errSetupInvalid)
			return
		}
		err = d.commitPreferences(*input.Revision, func(doc *settingsDocument) { doc.LogLevel = input.Level })
		if errors.Is(err, errStaleRevision) {
			writeError(w, 409, errStaleRevision)
			return
		}
		if err != nil {
			writeError(w, 500, errors.New("Could not save log level. Check storage and retry."))
			return
		}
		// The profile has one logger. Keep structured lifecycle facts and counters
		// independent of the optional diagnostic message threshold.
		zerolog.SetGlobalLevel(level)
	}
	level := zerolog.GlobalLevel().String()
	if !validLogLevel(level) {
		level = "info"
	}
	writeJSON(w, 200, loggingStatus{Revision: d.current.Revision, Level: level})
}
