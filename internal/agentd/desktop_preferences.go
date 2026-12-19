package agentd

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

func desktopEditAllowed(w http.ResponseWriter, r *http.Request, singleUser bool, raw map[string]json.RawMessage, field string) bool {
	if !singleUser || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return false
	}
	if (field != "" && (len(raw) != 2 || raw[field] == nil || string(raw[field]) == "null")) || raw["settingsRevision"] == nil || string(raw["settingsRevision"]) == "null" {
		writeError(w, http.StatusBadRequest, errSetupInvalid)
		return false
	}
	return true
}

func validDecisions(d config.DecisionsConfig) bool {
	return len(d.Endpoint) <= 2048 && len(d.Model) <= 512 && d.Endpoint == strings.TrimSpace(d.Endpoint) && d.Model == strings.TrimSpace(d.Model) &&
		len(d.APIKeySecret) <= 256 && d.APIKeySecret == strings.TrimSpace(d.APIKeySecret) && strings.IndexFunc(d.APIKeySecret, unicode.IsControl) < 0 &&
		!strings.ContainsAny(d.Endpoint, "?#") && strings.IndexFunc(d.Model, unicode.IsControl) < 0 && validateDecisionDefaults(d) == nil
}

// The handler serializes changes under settingsMu. Only publish values once
// the expected revision is durable. A stale or failed edit leaves workers alone.
func (a *app) commitDesktopEdit(w http.ResponseWriter, revision uint64, edit func(*settingsDocument)) bool {
	err := a.desktopSettings.commitPreferences(revision, edit)
	if errors.Is(err, errStaleRevision) {
		writeError(w, http.StatusConflict, err)
		return false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("Could not save desktop settings."))
		return false
	}
	return true
}

func (a *app) saveDesktopDecisions(w http.ResponseWriter, patch map[string]any, revision uint64) {
	fields, _ := patch["decisions"].(map[string]any)
	endpoint, okEndpoint := fields["endpoint"].(string)
	model, okModel := fields["model"].(string)
	want := 2
	secret, okSecret := "", true
	if value, present := fields["apiKeySecret"]; present {
		want++
		secret, okSecret = value.(string)
	}
	d := config.DecisionsConfig{Endpoint: strings.TrimSpace(endpoint), Model: strings.TrimSpace(model), APIKeySecret: strings.TrimSpace(secret)}
	if len(patch) != 1 || len(fields) != want || !okEndpoint || !okModel || !okSecret || !validDecisions(d) {
		writeError(w, http.StatusBadRequest, errors.New("Check the decision endpoint, model and API key secret, or clear all three to reset."))
		return
	}
	if a.commitDesktopEdit(w, revision, func(doc *settingsDocument) { doc.Decisions = &d }) {
		a.decisionsOverride.Store(&d)
		writeJSON(w, http.StatusOK, a.currentAgentdSettings())
	}
}
