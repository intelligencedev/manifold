package agentd

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"

	"manifold/internal/browser"
	"manifold/internal/browser/chromium"
	"manifold/internal/config"
)

func initBrowserChat(ctx context.Context, db *sql.DB, c config.BrowserRoute) (*browser.Chat, error) {
	d, err := chromium.New(c.Shell)
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	rand.Read(key)
	svc, err := browser.New(ctx, db, d, key)
	if err != nil {
		return nil, err
	}
	if err = svc.Prune(ctx); err != nil {
		return nil, err
	}
	return browser.NewManagedChat(svc, c.Origins, c.Drafts)
}

func (a *app) browserSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	user, e := a.requireUserID(r)
	if e != nil {
		w.WriteHeader(401)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		w.WriteHeader(403)
		return
	}
	if a.browserChat == nil || !a.cfg.Browser.AllowsRoute("headless") {
		w.WriteHeader(204)
		return
	}
	a.browserSessionFor(w, r, a.browserChat, user)
}
func (a *app) browserSessionFor(w http.ResponseWriter, r *http.Request, chat *browser.Chat, user int64) {
	var e error
	var filter *int64
	if a.cfg.Auth.Enabled {
		filter = &user
	}
	id := r.URL.Query().Get("session_id")
	if id == "" {
		w.WriteHeader(400)
		return
	}
	a.chatProjectMu.Lock()
	defer a.chatProjectMu.Unlock()
	sess, e := a.chatStore.GetSession(r.Context(), filter, id)
	if e != nil || sess.ProjectID == "" {
		w.WriteHeader(404)
		return
	}
	switch r.Method {
	case "GET":
		if idPreview := r.URL.Query().Get("preview"); idPreview != "" {
			if r.Header.Get("X-Manifold-Browser") != "1" {
				w.WriteHeader(403)
				return
			}
			data, err := chat.Preview(r.Context(), user, id, sess.ProjectID, idPreview)
			if err != nil {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
			return
		}
	case "POST", "DELETE":
		if r.Header.Get("X-Manifold-Browser") != "1" {
			w.WriteHeader(403)
			return
		}
		if r.Method == "DELETE" {
			chat.Stop(user, id)
		} else {
			var req struct {
				Review  string `json:"review"`
				Accept  *bool  `json:"accept"`
				Origin  string `json:"origin"`
				Project string `json:"project"`
			}
			d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
			d.DisallowUnknownFields()
			if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Project != sess.ProjectID {
				w.WriteHeader(403)
				return
			}
			if req.Accept != nil && req.Origin == "" {
				e = chat.Decide(user, id, sess.ProjectID, req.Review, *req.Accept)
			} else if req.Review == "" && req.Accept == nil {
				e = chat.Arm(user, id, sess.ProjectID, req.Origin)
			} else {
				e = browser.Denied
			}
			if e != nil {
				w.WriteHeader(403)
				return
			}
		}
	default:
		w.WriteHeader(405)
		return
	}
	_ = json.NewEncoder(w).Encode(struct {
		browser.Status
		Project string `json:"project"`
	}{chat.Status(user, id, sess.ProjectID), sess.ProjectID})
}
