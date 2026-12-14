package agentd

import (
	"encoding/json"
	"io"
	"net/http"

	"manifold/internal/desktopauth"
	"manifold/internal/signals"
)

func (a *app) safariSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || a.cfg.Auth.Enabled || r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("X-Manifold-Browser") != "1" {
		w.WriteHeader(403)
		return
	}
	if a.safariSessions == nil || !a.cfg.Browser.AllowsRoute("safari") {
		w.WriteHeader(204)
		return
	}
	id := r.URL.Query().Get("session_id")
	if id == "" {
		w.WriteHeader(400)
		return
	}
	user := int64(systemUserID)
	if r.Method == http.MethodDelete {
		a.safariSessions.Stop(user, id)
		w.WriteHeader(204)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	a.chatProjectMu.Lock()
	session, err := a.chatStore.GetSession(r.Context(), nil, id)
	a.chatProjectMu.Unlock()
	if err != nil || session.ProjectID == "" {
		w.WriteHeader(204)
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Project string `json:"project"`
			Code    string `json:"code"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Project != session.ProjectID ||
			a.safariSessions.Arm(signals.WithRecorder(r.Context(), a.recorder), user, id, session.ProjectID, body.Code) != nil {
			w.WriteHeader(403)
			return
		}
		a.chatProjectMu.Lock()
		current, err := a.chatStore.GetSession(r.Context(), nil, id)
		a.chatProjectMu.Unlock()
		if err != nil || current.ProjectID != session.ProjectID {
			a.safariSessions.Stop(user, id)
			w.WriteHeader(409)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"project": session.ProjectID, "active": a.safariSessions.Active(user, id, session.ProjectID)})
}
