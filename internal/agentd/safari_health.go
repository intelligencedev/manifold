package agentd

import (
	"encoding/json"
	"net/http"

	"manifold/internal/desktopauth"
)

func (a *app) safariHealthCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if !desktopauth.Verified(r) || r.Header.Get("X-Manifold-Browser") != "1" || r.Header.Get("Sec-Fetch-Site") == "cross-site" || a.cfg.Auth.Enabled {
		w.WriteHeader(403)
		return
	}
	if r.ContentLength != 0 || r.URL.RawQuery != "" {
		w.WriteHeader(400)
		return
	}
	status := "off"
	if a.cfg.Browser.AllowsRoute("safari") {
		status = a.safariHealth.Check(r.Context())
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
}
