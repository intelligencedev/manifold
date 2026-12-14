package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"manifold/internal/browser"
	"manifold/internal/desktopauth"
)

type browserPolicy interface {
	Preferences(context.Context, int64) (browser.Preferences, error)
	Update(context.Context, int64, browser.Preferences) error
}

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
	managed := a.cfg.Browser.AllowsRoute("headless")
	chrome := a.cfg.Browser.AllowsRoute("chrome") && a.chromeBrowser != nil
	if chrome && (!desktopauth.Verified(r) || a.cfg.Auth.Enabled || r.Header.Get("X-Manifold-Browser") != "1") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !managed && !chrome {
		w.WriteHeader(204)
		return
	}
	var policy browserPolicy
	switch {
	case chrome:
		policy = a.chromeBrowser
	case a.browserChat != nil:
		policy = a.browserChat
	default:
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
		err = policy.Update(r.Context(), user, browser.Preferences{Revision: *body.Revision, Paused: *body.Paused, TextOnly: *body.TextOnly, NoEdits: *body.NoEdits})
		if err != nil {
			if errors.Is(err, browser.Stale) {
				w.WriteHeader(http.StatusConflict)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		// Both drivers read the same per-owner restrictions. Drop any grant
		// made under the previous preferences, including a pending review.
		if chrome && a.browserChat != nil {
			a.browserChat.StopOwner(user)
		}
	default:
		w.WriteHeader(405)
		return
	}
	p, err := policy.Preferences(r.Context(), user)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	managedReady := managed && a.browserChat != nil
	drafts := managedReady && a.cfg.Browser.Headless.Drafts || chrome && a.cfg.Browser.Chrome.Drafts && a.cfg.Browser.ConnectedWrites
	sites := []string{}
	if managedReady && len(a.cfg.Browser.Headless.Origins) > 0 {
		sites = a.cfg.Browser.Headless.Origins
	}
	_ = json.NewEncoder(w).Encode(struct {
		Preferences        browser.Preferences `json:"preferences"`
		Sites              []string            `json:"sites"`
		Drafts             bool                `json:"drafts"`
		Chrome             bool                `json:"chrome"`
		Managed            bool                `json:"managed"`
		ManagedUnavailable bool                `json:"managedUnavailable,omitempty"`
	}{p, sites, drafts, chrome, managedReady, managed && !managedReady})
}
