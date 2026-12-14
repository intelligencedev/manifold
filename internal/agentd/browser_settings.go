package agentd

import (
	"encoding/json"
	"io"
	"net/http"

	"manifold/internal/browser"
)

func (a *app) browserSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	user, err := a.requireUserID(r)
	if err != nil {
		w.WriteHeader(401)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		w.WriteHeader(403)
		return
	}
	if !a.cfg.Browser.AllowsRoute("headless") {
		w.WriteHeader(204)
		return
	}
	if a.browserChat == nil {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(struct {
				Unavailable bool `json:"unavailable"`
			}{true})
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	switch r.Method {
	case "GET":
	case "PATCH":
		if r.Header.Get("X-Manifold-Browser") != "1" {
			w.WriteHeader(403)
			return
		}
		var body struct {
			Revision                  *int64 `json:"revision"`
			Paused, TextOnly, NoEdits *bool
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF || body.Revision == nil || body.Paused == nil || body.TextOnly == nil || body.NoEdits == nil {
			w.WriteHeader(400)
			return
		}
		err = a.browserChat.Update(r.Context(), user, browser.Preferences{Revision: *body.Revision, Paused: *body.Paused, TextOnly: *body.TextOnly, NoEdits: *body.NoEdits})
		if err != nil {
			w.WriteHeader(409)
			return
		}
		// Both drivers read the same per-owner restrictions. Drop any grant
		// made under the previous preferences, including a pending review.
		if connected := a.chromeBrowser.Chat(); connected != nil {
			connected.StopOwner(user)
		}
	default:
		w.WriteHeader(405)
		return
	}
	p, err := a.browserChat.Preferences(r.Context(), user)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	_ = json.NewEncoder(w).Encode(struct {
		Preferences browser.Preferences `json:"preferences"`
		Sites       []string            `json:"sites"`
		Drafts      bool                `json:"drafts"`
	}{p, a.cfg.Browser.Headless.Origins, a.cfg.Browser.Headless.Drafts})
}
