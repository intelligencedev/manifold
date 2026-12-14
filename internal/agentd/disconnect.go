package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"manifold/internal/desktopauth"
)

// All workers release their provider at Quit. Until then the current client
// remains active, and the next launch must not rehydrate a legacy credential.
func (a *app) disconnectPrimary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var input struct {
		Revision *uint64 `json:"revision"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || input.Revision == nil {
		writeError(w, 400, errSetupInvalid)
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	d := a.desktopSettings
	if d == nil || !a.profileOwnsPrimary() {
		writeError(w, 409, errStaleRevision)
		return
	}
	err := d.commitPreferences(*input.Revision, func(doc *settingsDocument) {
		doc.Primary = verifiedProvider{}
		doc.BeforeSetup = true
		doc.Disconnected = true
	})
	if errors.Is(err, errStaleRevision) {
		writeError(w, 409, err)
		return
	}
	if err != nil {
		writeError(w, 500, errors.New("could not save disconnect. Check storage and retry"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]uint64{"revision": d.current.Revision})
}
